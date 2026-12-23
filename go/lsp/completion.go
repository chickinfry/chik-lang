package lsp

import (
	"strings"

	chiklang "github.com/chickinfry/chik-lang/go"
)

type scopeKind int

const (
	scopeBlock scopeKind = iota
	scopeRecord
	scopeList
	scopeParen
)

type scopeFrame struct {
	kind      scopeKind
	name      string
	lastKey   string
	expectVal bool
	hasValue  bool
	hasMain   bool
}

type completionKindResult int

const (
	completionGeneral completionKindResult = iota
	completionNone
	completionExact
)

type completionContext struct {
	kind  completionKindResult
	items []CompletionItem
}

// cursorCompletion inspects the lexer tokens, trivia, and lexical diagnostics
// from chiklang.Parse up to offset so completion matches the parser's exact
// lexical rules (comments, strings, invalid escapes, and newlines) even when
// the document is incomplete.
func cursorCompletion(source string, offset int) completionContext {
	if offset < 0 {
		offset = 0
	}
	if offset > len(source) {
		offset = len(source)
	}

	file := chiklang.Parse("completion.chik", source)

	if isInsideCommentOrString(source, file, offset) {
		return completionContext{kind: completionNone}
	}

	cursorLine := lineAtOffset(source, offset)

	var stack []scopeFrame
	var lastIdent string
	var prevKind string
	var prevTok chiklang.Token
	hasPrev := false

	top := func() *scopeFrame {
		if len(stack) == 0 {
			return nil
		}
		return &stack[len(stack)-1]
	}

	resetEntry := func() {
		if f := top(); f != nil && f.kind != scopeList {
			f.expectVal = false
			f.hasValue = false
			f.lastKey = ""
		}
	}

	popMatching := func(closer string) {
		for idx := len(stack) - 1; idx >= 0; idx-- {
			k := stack[idx].kind
			matches := (closer == "}" && (k == scopeBlock || k == scopeRecord)) ||
				(closer == "]" && k == scopeList) ||
				(closer == ")" && k == scopeParen)
			if !matches {
				continue
			}
			stack = stack[:idx]
			if f := top(); f != nil && f.expectVal {
				f.hasValue = true
			}
			return
		}
		// Unmatched closer (e.g. an extra `]`): ignore so outer blocks stay open.
	}

	tokens := file.Tokens
	for i := 0; i < len(tokens); i++ {
		tok := tokens[i]
		if tok.Kind == chiklang.EOF || tok.Start >= offset {
			break
		}

		// A new line after a completed value starts a new entry. A newline
		// immediately after `:` (before any value) keeps expectVal active.
		if f := top(); hasPrev && f != nil && f.kind != scopeList && f.expectVal && f.hasValue && tok.Line != prevTok.Line {
			resetEntry()
		}

		switch tok.Kind {
		case chiklang.Ident:
			// `key:` on a line cannot be a list element or a continuation of an
			// abandoned `prevKey:` on a previous line; recover before reading key.
			startsEntry := i+1 < len(tokens) &&
				tokens[i+1].Kind == chiklang.Punct && tokens[i+1].Text == ":" && tokens[i+1].Line == tok.Line
			if startsEntry {
				if f := top(); f != nil && f.kind == scopeList {
					stack = stack[:len(stack)-1]
					if parent := top(); parent != nil {
						parent.expectVal = false
						parent.hasValue = false
						parent.lastKey = ""
					}
				} else if f != nil && f.expectVal && !f.hasValue && hasPrev && tok.Line != prevTok.Line {
					resetEntry()
				}
			}
			if f := top(); f != nil && f.expectVal {
				f.hasValue = true
			}
			lastIdent = tok.Text
			prevKind = "ident"

		case chiklang.String, chiklang.Number:
			if f := top(); f != nil && f.expectVal {
				f.hasValue = true
			}
			lastIdent = ""
			prevKind = "scalar"

		case chiklang.Punct:
			switch tok.Text {
			case ":":
				if f := top(); f != nil && (f.kind == scopeBlock || f.kind == scopeRecord) && lastIdent != "" {
					f.lastKey = lastIdent
					f.expectVal = true
					f.hasValue = false
				}
				prevKind = ":"
			case ";", ",":
				if f := top(); f != nil {
					if f.kind == scopeList && tok.Text == "," {
						f.expectVal = true
						f.hasValue = false
					} else {
						resetEntry()
					}
				}
				lastIdent = ""
				prevKind = ","
			case "{":
				kind := scopeBlock
				name := lastIdent
				if prevKind == ":" || prevKind == "(" || prevKind == "[" || prevKind == "," || prevKind == "=" || prevKind == ">" {
					kind = scopeRecord
					if f := top(); f != nil && f.lastKey != "" && prevKind == ":" {
						name = f.lastKey
					} else {
						name = ""
					}
				} else if f := top(); f != nil && f.kind == scopeBlock && f.name == "databases" && name == "main" {
					f.hasMain = true
				}
				stack = append(stack, scopeFrame{kind: kind, name: name})
				lastIdent = ""
				prevKind = "{"
			case "[":
				name := ""
				if f := top(); f != nil && f.expectVal && f.lastKey != "" {
					name = f.lastKey
				}
				stack = append(stack, scopeFrame{kind: scopeList, name: name, expectVal: true})
				lastIdent = ""
				prevKind = "["
			case "(":
				stack = append(stack, scopeFrame{kind: scopeParen, name: lastIdent})
				lastIdent = ""
				prevKind = "("
			case "}", "]", ")":
				popMatching(tok.Text)
				lastIdent = ""
				prevKind = "closer"
			case "-":
				if i+1 < len(tokens) && tokens[i+1].Kind == chiklang.Punct && tokens[i+1].Text == ">" && tokens[i+1].Start == tok.End {
					i++
					prevTok = tokens[i]
					hasPrev = true
					prevKind = ">"
					continue
				}
				// Hyphen inside an unquoted value (e.g. email-p) keeps expectVal active.
				prevKind = "-"
			case "=":
				lastIdent = ""
				prevKind = "="
			default:
				lastIdent = ""
				prevKind = "other"
			}
		}

		prevTok = tok
		hasPrev = true
	}

	f := top()
	if f == nil {
		return completionContext{kind: completionGeneral}
	}

	// Directly inside `databases { ... }` expecting a database name.
	if f.kind == scopeBlock && f.name == "databases" && !f.expectVal && len(stack) == 1 {
		if f.hasMain {
			return completionContext{kind: completionNone}
		}
		return completionContext{
			kind: completionExact,
			items: []CompletionItem{
				{Label: "main", Kind: 14, Detail: "default database"},
			},
		}
	}

	if f.expectVal {
		// Suppress value completions after a finished value (e.g.
		// `server: typescript |`, `vault: { primary: chickinfry } |`, or
		// `methods: [email-password |]`). Keep offering while the cursor is
		// inside or at the end of an identifier or hyphen token.
		if f.hasValue {
			stillTyping := hasPrev && prevTok.Start < offset && offset <= prevTok.End &&
				(prevTok.Kind == chiklang.Ident || (prevTok.Kind == chiklang.Punct && prevTok.Text == "-"))
			if !stillTyping {
				return completionContext{kind: completionGeneral}
			}
		} else if f.kind != scopeList && hasPrev && cursorLine != prevTok.Line && nextTokenStartsEntryOnLine(tokens, offset, cursorLine) {
			return completionContext{kind: completionGeneral}
		}
		if key := enumKeyForScope(stack); key != "" {
			if values, ok := chiklang.EnumValues(key); ok {
				items := make([]CompletionItem, 0, len(values))
				for _, value := range values {
					items = append(items, CompletionItem{Label: value, Kind: 12, Detail: key})
				}
				return completionContext{kind: completionExact, items: items}
			}
		}
	}

	return completionContext{kind: completionGeneral}
}

// isInsideCommentOrString reports whether offset lies inside a comment or
// string literal using the lexer's trivia, tokens, and lexical diagnostics.
func isInsideCommentOrString(source string, file *chiklang.File, offset int) bool {
	for _, t := range file.Trivia {
		if t.Kind != chiklang.Comment {
			continue
		}
		if t.Block {
			if t.Start < offset && offset < t.End {
				return true
			}
		} else if t.Start < offset && offset <= t.End {
			return true
		}
	}
	for _, tok := range file.Tokens {
		if tok.Kind == chiklang.EOF || tok.Start >= offset {
			break
		}
		if tok.Kind == chiklang.String && tok.Start < offset && offset < tok.End {
			return true
		}
	}
	for i, d := range file.Diagnostics {
		start := posOffset(source, d.Range.Start)
		end := posOffset(source, d.Range.End)
		switch d.Code {
		case chiklang.CodeUnterminatedString, chiklang.CodeUnterminatedComment:
			// Unterminated block comments and strings run through their end
			// offset (EOF or right before '\n'), so offset == end is inside.
			if start < offset && offset <= end {
				return true
			}
		case chiklang.CodeInvalidEscape:
			// go/lexer.go emits no String token when a string hits an invalid
			// escape and reports only the escape range; find the opening '"'
			// in the unlexed gap before the escape.
			gapStart := prevLexedEnd(source, file, start, i)
			if idx := strings.IndexByte(source[gapStart:start], '"'); idx >= 0 {
				strStart := gapStart + idx
				endsWithNewline := end > 0 && end <= len(source) && source[end-len("\n")] == '\n'
				if strStart < offset && (offset < end || (offset == end && !endsWithNewline)) {
					return true
				}
			}
		case chiklang.CodeNestedComment:
			// go/lexer.go emits no Trivia for the outer block comment when it
			// hits an inner '/*'; find the outer '/*' in the unlexed gap.
			gapStart := prevLexedEnd(source, file, start, i)
			if idx := strings.Index(source[gapStart:start], "/*"); idx >= 0 {
				outerStart := gapStart + idx
				if outerStart < offset && offset <= start {
					return true
				}
			}
		}
	}
	return false
}

func prevLexedEnd(source string, file *chiklang.File, limit, skipDiag int) int {
	best := 0
	for _, tok := range file.Tokens {
		if tok.Kind == chiklang.EOF || tok.End > limit {
			continue
		}
		if tok.End > best {
			best = tok.End
		}
	}
	for _, t := range file.Trivia {
		if t.End > limit {
			continue
		}
		if t.End > best {
			best = t.End
		}
	}
	for i, d := range file.Diagnostics {
		if i == skipDiag {
			continue
		}
		end := posOffset(source, d.Range.End)
		if end <= limit && end > best {
			best = end
		}
	}
	return best
}

func nextTokenStartsEntryOnLine(tokens []chiklang.Token, offset, line int) bool {
	for i := 0; i < len(tokens); i++ {
		tok := tokens[i]
		if tok.Kind == chiklang.EOF || tok.Line > line {
			return false
		}
		if tok.Start < offset || tok.Line != line {
			continue
		}
		return tok.Kind == chiklang.Ident && i+1 < len(tokens) &&
			tokens[i+1].Kind == chiklang.Punct && tokens[i+1].Text == ":" && tokens[i+1].Line == line
	}
	return false
}

func lineAtOffset(source string, offset int) int {
	line := 1
	for i := 0; i < offset && i < len(source); i++ {
		if source[i] == '\n' {
			line++
		}
	}
	return line
}

func posOffset(source string, pos chiklang.Pos) int {
	line, col := 1, 1
	for i, r := range source {
		if line == pos.Line && col == pos.Column {
			return i
		}
		if r == '\n' {
			line++
			col = 1
		} else {
			col++
		}
	}
	return len(source)
}

func enumKeyForScope(stack []scopeFrame) string {
	n := len(stack)
	if n == 0 {
		return ""
	}
	f := stack[n-1]
	root := stack[0]
	if root.kind != scopeBlock {
		return ""
	}

	switch root.name {
	case "project":
		if n == 1 {
			switch f.lastKey {
			case "server":
				return "project.server"
			case "vault":
				return "project.vault"
			case "realtime":
				return "project.realtime"
			}
		}
		if n == 2 && f.kind == scopeList && f.name == "clients" {
			return "project.clients"
		}
		if n == 2 && f.kind == scopeRecord {
			switch f.name {
			case "storage":
				return "project.storage"
			case "kv":
				return "project.kv"
			case "vault":
				return "project.vault"
			}
		}

	case "databases":
		if n == 2 && stack[1].kind == scopeBlock && f.lastKey == "profile" {
			return "databases.profile"
		}
		if n == 6 &&
			stack[1].kind == scopeBlock &&
			stack[2].kind == scopeBlock && stack[2].name == "tables" &&
			stack[3].kind == scopeBlock &&
			stack[4].kind == scopeBlock && stack[4].name == "columns" &&
			stack[5].kind == scopeRecord && f.lastKey == "type" {
			return "databases.column.type"
		}
		if n == 7 &&
			stack[1].kind == scopeBlock &&
			stack[2].kind == scopeBlock && stack[2].name == "tables" &&
			stack[3].kind == scopeBlock &&
			stack[4].kind == scopeBlock && stack[4].name == "columns" &&
			stack[5].kind == scopeRecord &&
			stack[6].kind == scopeRecord && stack[6].name == "default" &&
			f.lastKey == "kind" {
			return "databases.default.kind"
		}
		if n == 7 &&
			stack[1].kind == scopeBlock &&
			stack[2].kind == scopeBlock && stack[2].name == "tables" &&
			stack[3].kind == scopeBlock &&
			stack[4].kind == scopeBlock && stack[4].name == "columns" &&
			stack[5].kind == scopeRecord &&
			stack[6].kind == scopeRecord && stack[6].name == "references" &&
			f.lastKey == "auth" {
			return "databases.references.auth"
		}

	case "clients":
		if n == 2 && f.kind == scopeRecord {
			switch f.lastKey {
			case "template":
				return "clients.template"
			case "api":
				return "clients.api"
			}
		}

	case "auth":
		if n == 1 {
			switch f.lastKey {
			case "account_linking":
				return "auth.account_linking"
			case "signup":
				return "auth.signup"
			}
		}
		if n == 2 && f.kind == scopeList && f.name == "methods" {
			return "auth.methods"
		}
		if n == 2 && f.kind == scopeRecord && f.name == "email" {
			switch f.lastKey {
			case "verification":
				return "auth.email.verification"
			case "transport":
				return "auth.email.transport"
			}
		}
		if n == 2 && f.kind == scopeRecord && f.name == "rate_limits" && f.lastKey == "signup" {
			return "auth.rate_limits.signup"
		}
		if n == 3 &&
			stack[1].kind == scopeRecord && stack[1].name == "rate_limits" &&
			stack[2].kind == scopeRecord && stack[2].name == "signup" &&
			f.lastKey == "signal" {
			return "auth.rate_limits.signup.signal"
		}

	case "analytics":
		if n == 2 && stack[1].kind == scopeBlock && stack[1].name == "collection" && f.lastKey == "consent" {
			return "analytics.collection.consent"
		}

	case "surveys":
		if n == 4 &&
			stack[1].kind == scopeBlock &&
			stack[2].kind == scopeBlock && stack[2].name == "questions" &&
			stack[3].kind == scopeBlock && f.lastKey == "type" {
			return "surveys.question.type"
		}

	case "jobs":
		if n == 3 &&
			stack[1].kind == scopeBlock &&
			stack[2].kind == scopeRecord && stack[2].name == "schedule" &&
			f.lastKey == "preset" {
			return "jobs.schedule.preset"
		}
	}

	return ""
}
