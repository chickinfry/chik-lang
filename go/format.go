package chiklang

import (
	"sort"
	"strings"
)

// Format rewrites a parsed file into the canonical layout.
//
// The separators are the Go style the decision fixed:
//   - a line break ends an entry inside a block, so a semicolon is dropped
//   - a construct that spans lines is broken inside { }, ( ), or [ ]
//   - items on one line separate with commas
//   - a trailing comma is kept on a multi-line list, object, or parameter list
//     and removed when the construct stays on one line
//
// Indentation is two spaces per open brace. Comments are kept.
type formatPiece struct {
	start   int
	end     int
	text    string
	line    int
	kind    TriviaKind
	tokKind Kind
	isToken bool
}

func Format(file *File) string {
	pieces := make([]formatPiece, 0, len(file.Tokens)+len(file.Trivia))
	for _, t := range file.Trivia {
		text := ""
		if t.Kind == Comment {
			text = strings.TrimSpace(t.Text)
		}
		pieces = append(pieces, formatPiece{start: t.Start, end: t.End, text: text, line: t.Range.Start.Line, kind: t.Kind})
	}
	for _, token := range file.Tokens {
		if token.Kind == EOF {
			continue
		}
		// A semicolon is a reader convenience, not part of the canonical form.
		if token.Kind == Punct && token.Text == ";" {
			continue
		}
		pieces = append(pieces, formatPiece{start: token.Start, end: token.End, text: rawToken(token), line: token.Line, tokKind: token.Kind, isToken: true})
	}
	sort.SliceStable(pieces, func(i, j int) bool { return pieces[i].start < pieces[j].start })
	breaks := semicolonBreaks(file.Tokens)

	var out strings.Builder
	depth := 0
	currentLine := 0
	lineDepth := 0
	var linePieces []formatPiece
	pendingCloser := false
	// commaSeparated records, for each open bracket, whether its entries
	// separate with commas. A list and a parameter list always do, a record does
	// too, and a block body ends its entries at a line break instead, so only a
	// block's last entry goes without a trailing comma.
	var commaSeparated []bool
	lastToken := ""
	flush := func() {
		if pendingCloser && len(linePieces) != 0 {
			last := linePieces[len(linePieces)-1].text
			if len(commaSeparated) != 0 && commaSeparated[len(commaSeparated)-1] && !isCloser(last) && last != "," && last != "{" && last != "[" && last != "(" && !strings.HasPrefix(last, "//") && !strings.HasPrefix(last, "/*") {
				linePieces = append(linePieces, formatPiece{text: ",", tokKind: Punct, isToken: true})
			}
		}
		pendingCloser = false
		if len(linePieces) == 0 {
			out.WriteString("\n")
			return
		}
		indent := lineDepth
		if indent < 0 {
			indent = 0
		}
		out.WriteString(strings.Repeat("  ", indent))
		out.WriteString(joinLine(linePieces))
		out.WriteString("\n")
		linePieces = linePieces[:0]
	}
	for index, p := range pieces {
		if p.kind == Newline {
			// A newline before a closer means the construct spans lines.
			for next := index + 1; next < len(pieces); next++ {
				if pieces[next].kind == Newline || pieces[next].text == "" {
					continue
				}
				pendingCloser = isCloser(pieces[next].text)
				break
			}
			flush()
			continue
		}
		if p.text == "" {
			continue
		}
		if (p.line != currentLine || breaks[p.start]) && len(linePieces) != 0 {
			pendingCloser = isCloser(p.text)
			flush()
		}
		if len(linePieces) == 0 {
			lineDepth = depth
			if p.text == "}" || p.text == ")" || p.text == "]" {
				lineDepth--
			}
		}
		currentLine = p.line
		linePieces = append(linePieces, p)
		switch p.text {
		case "{":
			// A brace after a colon, a bracket, a comma, an equals sign, or an arrow
			// opens a record; after a name it opens a block.
			commaSeparated = append(commaSeparated, lastToken == ":" || lastToken == "(" || lastToken == "[" || lastToken == "," || lastToken == "=" || lastToken == ">")
			depth++
		case "(", "[":
			commaSeparated = append(commaSeparated, true)
			depth++
		case "}", ")", "]":
			if len(commaSeparated) != 0 {
				commaSeparated = commaSeparated[:len(commaSeparated)-1]
			}
			if depth > 0 {
				depth--
			}
		}
		lastToken = p.text
	}
	if len(linePieces) != 0 {
		flush()
	}
	return out.String()
}

// FormatChecked formats a file only when the result can replace the source.
// A file with diagnostics may have lost bytes in the lexer (an unclosed string,
// an unexpected character), so formatting it would drop what the user typed.
// The output must parse cleanly too, so a formatter fault never reaches a file
// or an editor buffer.
func FormatChecked(file *File) (string, bool) {
	if len(file.Diagnostics) != 0 {
		return "", false
	}
	formatted := Format(file)
	if len(Parse(file.Path, formatted).Diagnostics) != 0 {
		return "", false
	}
	return formatted, true
}

// semicolonBreaks returns the token offsets that must start a new line because
// a semicolon separated two entries on one line. Dropping the semicolon alone
// would join the entries into one the parser rejects. As gofmt does, the entry
// after the semicolon goes on its own line, and so do the first entry and the
// closing brace of every enclosing block that shared the line.
func semicolonBreaks(tokens []Token) map[int]bool {
	breaks := map[int]bool{}
	type open struct {
		index int
		split bool
	}
	var stack []open
	for i, token := range tokens {
		if token.Kind != Punct {
			continue
		}
		switch token.Text {
		case "{", "(", "[":
			stack = append(stack, open{index: i})
		case "}", ")", "]":
			if len(stack) == 0 {
				continue
			}
			if stack[len(stack)-1].split {
				breaks[token.Start] = true
			}
			stack = stack[:len(stack)-1]
		case ";":
			next := i + 1
			for next < len(tokens) && tokens[next].Kind == Punct && tokens[next].Text == ";" {
				next++
			}
			if next >= len(tokens) || tokens[next].Kind == EOF || tokens[next].Line != token.Line || tokens[next].Kind == Punct && isCloser(tokens[next].Text) {
				continue
			}
			breaks[tokens[next].Start] = true
			for depth := len(stack) - 1; depth >= 0 && !stack[depth].split && tokens[stack[depth].index].Text == "{"; depth-- {
				stack[depth].split = true
				breaks[tokens[stack[depth].index+1].Start] = true
			}
		}
	}
	return breaks
}

// joinLine applies spacing between the tokens of one line, then removes a
// trailing comma, which only belongs on a construct that spans lines.
func joinLine(tokens []formatPiece) string {
	// A trailing comma belongs on a construct that spans lines. When the
	// closing bracket is on the same line, the comma is removed.
	if len(tokens) >= 2 && isCloser(tokens[len(tokens)-1].text) && tokens[len(tokens)-2].text == "," {
		tokens = append(tokens[:len(tokens)-2], tokens[len(tokens)-1])
	}
	var out strings.Builder
	var previous formatPiece
	inHyphenWord := false
	for index, token := range tokens {
		if index > 0 {
			next := ""
			if index+1 < len(tokens) {
				next = tokens[index+1].text
			}
			adjacent := previous.isToken && token.isToken && token.start == previous.end
			if !adjacent {
				inHyphenWord = false
			}
			hyphen := isHyphenWordJoin(previous.tokKind, previous.text, token.tokKind, token.text, next, adjacent, inHyphenWord)
			if !hyphen && needsSpace(previous.text, token.text, inHyphenWord) {
				out.WriteString(" ")
			}
			inHyphenWord = hyphen
		}
		out.WriteString(token.text)
		previous = token
	}
	return out.String()
}

func isHyphenWordJoin(prevKind Kind, prevText string, currKind Kind, currText, nextText string, adjacent, inHyphenWord bool) bool {
	if !adjacent {
		return false
	}
	if currText == "-" && nextText != ">" {
		return prevKind == Ident || (prevKind == Number && inHyphenWord)
	}
	if prevText == "-" && currKind == Ident && inHyphenWord {
		return true
	}
	if currKind == Number && strings.HasPrefix(currText, "-") && !strings.Contains(currText, ".") {
		return prevKind == Ident || inHyphenWord
	}
	if inHyphenWord && prevKind == Number && currKind == Ident {
		return true
	}
	return false
}

func needsSpace(previous, current string, inHyphenWord bool) bool {
	// "->" is two tokens and reads as one operator.
	if previous == "->" {
		return false
	}
	if previous == "-" {
		return current != ">" && !inHyphenWord
	}
	if previous == ":" {
		return true
	}
	if previous == "(" || previous == "[" || previous == "<" || previous == "." {
		return false
	}
	if current == ")" || current == "]" || current == ">" || current == "," || current == "?" || current == "." || current == ":" {
		return false
	}
	// A default literal stands on its own after `=`, so a list or a record
	// keeps a space there instead of attaching like `T[]`.
	if previous == "=" {
		return true
	}
	// The next item of a list, such as a nested list in a default.
	if previous == "," {
		return true
	}
	// A call or a generic application attaches to its name.
	if current == "(" || current == "[" || current == "<" {
		return false
	}
	// A closing brace that stays on a line takes a space before it, unless the
	// record is empty.
	if current == "}" {
		return previous != "{"
	}
	return true
}

func isCloser(token string) bool {
	return token == "]" || token == "}" || token == ")"
}
