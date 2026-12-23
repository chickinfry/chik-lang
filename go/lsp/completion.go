package lsp

import (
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

// cursorCompletion inspects source text up to offset (without requiring a valid
// parse tree) so completions work in incomplete files with syntax errors.
func cursorCompletion(source string, offset int) completionContext {
	if offset < 0 {
		offset = 0
	}
	if offset > len(source) {
		offset = len(source)
	}

	var stack []scopeFrame
	var lastIdent string
	var prevToken string // ":", "=", "(", "[", ",", ">", "ident", "other"
	inString := false
	inLineComment := false
	inBlockComment := false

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

	markValue := func() {
		if f := top(); f != nil && f.expectVal {
			f.hasValue = true
		}
	}

	for i := 0; i < offset; i++ {
		ch := source[i]
		if inLineComment {
			if ch == '\n' {
				inLineComment = false
				resetEntry()
				prevToken = "other"
				lastIdent = ""
			}
			continue
		}
		if inBlockComment {
			if ch == '*' && i+1 < offset && source[i+1] == '/' {
				inBlockComment = false
				i++
			}
			continue
		}
		if inString {
			if ch == '\\' && i+1 < offset {
				i++
				continue
			}
			if ch == '\n' {
				inString = false
				resetEntry()
				prevToken = "other"
				lastIdent = ""
				continue
			}
			if ch == '"' {
				inString = false
				markValue()
				prevToken = "other"
				lastIdent = ""
			}
			continue
		}

		switch {
		case ch == '/' && i+1 < offset && source[i+1] == '/':
			inLineComment = true
			i++
		case ch == '/' && i+1 < offset && source[i+1] == '*':
			inBlockComment = true
			i++
		case ch == '"':
			inString = true
		case ch == ' ' || ch == '\t' || ch == '\r':
			// Whitespace does not change scope.
		case ch == '\n':
			resetEntry()
			if f := top(); f == nil || f.kind != scopeList {
				prevToken = "other"
				lastIdent = ""
			}
		case isIdentStartByte(ch):
			start := i
			for i < offset && isIdentPartByte(source[i]) {
				i++
			}
			word := source[start:i]
			i-- // loop will increment
			markValue()
			lastIdent = word
			prevToken = "ident"
		case ch == ':':
			if f := top(); f != nil && (f.kind == scopeBlock || f.kind == scopeRecord) && lastIdent != "" {
				f.lastKey = lastIdent
				f.expectVal = true
				f.hasValue = false
			}
			prevToken = ":"
		case ch == ';' || ch == ',':
			if f := top(); f != nil {
				if f.kind == scopeList && ch == ',' {
					f.expectVal = true
					f.hasValue = false
				} else {
					resetEntry()
				}
			}
			prevToken = ","
			lastIdent = ""
		case ch == '{':
			kind := scopeBlock
			name := lastIdent
			if prevToken == ":" || prevToken == "(" || prevToken == "[" || prevToken == "," || prevToken == "=" || prevToken == ">" {
				kind = scopeRecord
				if f := top(); f != nil && f.lastKey != "" && prevToken == ":" {
					name = f.lastKey
				} else {
					name = ""
				}
			}
			stack = append(stack, scopeFrame{kind: kind, name: name})
			prevToken = "{"
			lastIdent = ""
		case ch == '[':
			name := ""
			if f := top(); f != nil && f.expectVal && f.lastKey != "" {
				name = f.lastKey
			}
			stack = append(stack, scopeFrame{kind: scopeList, name: name, expectVal: true})
			prevToken = "["
			lastIdent = ""
		case ch == '(':
			stack = append(stack, scopeFrame{kind: scopeParen, name: lastIdent})
			prevToken = "("
			lastIdent = ""
		case ch == '}' || ch == ']' || ch == ')':
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
			markValue()
			prevToken = "other"
			lastIdent = ""
		case ch == '-':
			if i+1 < offset && source[i+1] == '>' {
				i++
				prevToken = ">"
			} else {
				// Hyphen inside an unquoted value like email-p keeps expectVal active.
				prevToken = "other"
			}
		case ch == '=':
			prevToken = "="
			lastIdent = ""
		default:
			prevToken = "other"
			lastIdent = ""
		}
	}

	if inString || inLineComment || inBlockComment {
		return completionContext{kind: completionNone}
	}

	f := top()
	if f == nil {
		return completionContext{kind: completionGeneral}
	}

	// Directly inside `databases { ... }` expecting a database name.
	if f.kind == scopeBlock && f.name == "databases" && !f.expectVal && len(stack) == 1 {
		return completionContext{
			kind: completionExact,
			items: []CompletionItem{
				{Label: "main", Kind: 14, Detail: "default database"},
			},
		}
	}

	if f.expectVal {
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

func isIdentStartByte(ch byte) bool {
	return ch == '_' || ch >= 'A' && ch <= 'Z' || ch >= 'a' && ch <= 'z'
}

func isIdentPartByte(ch byte) bool {
	return isIdentStartByte(ch) || ch >= '0' && ch <= '9'
}
