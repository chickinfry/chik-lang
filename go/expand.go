package chiklang

import "fmt"

// maxExpandedTypeChars bounds the bytes of YAML written while expanding
// types for one file. YAML describes a record at every use, so two types
// that each hold the next one twice double the result at every level. The
// limit is set by an ordinary large project rather than by the examples in
// this repository, which expand to a few kilobytes at most: a thousand
// operations that each take and return a type of a hundred fields reach
// about 5 MiB without any type reused inside another.
const maxExpandedTypeChars int64 = 16 << 20

// minFieldChars is the least a record field adds to the expansion. A walk that
// cannot know a size in advance counts its fields at this rate.
const minFieldChars = int64(len("a: {type: string}, "))

// expansionCharsCeil keeps the size arithmetic from overflowing: a computed
// size never exceeds this, which is far past the file limit.
const expansionCharsCeil = int64(1) << 60

func addCapped(a, b int64) int64 {
	if a >= expansionCharsCeil || b >= expansionCharsCeil || a+b > expansionCharsCeil {
		return expansionCharsCeil
	}
	return a + b
}

// typeSize is the remembered size of one type expression's expansion: the
// fields it writes, the bytes of the expansion text, and the deepest record
// nesting. cyclic marks a type whose expansion cannot finish.
type typeSize struct {
	fields   int64
	chars    int64
	depth    int64
	cyclic   bool
	nullable bool
}

// cyclicSize answers a size query that reaches a type already being
// measured: the type refers to itself, so its expansion has no size.
var cyclicSize = &typeSize{cyclic: true}

// resolvedAlias is a declared type followed to the end of its chain of
// references and nullable markers. node is the terminal: a record, a list, or
// a reference that is not followed further. last is the declaration that holds
// node, and nullables counts the markers on the way.
type resolvedAlias struct {
	node      *Node
	last      string
	nullables int
	cyclic    bool
}

// aliasKey names one remembered chain. The stream and analytics checks stop at
// a built-in name even where a declaration reuses it; the converter follows
// the declaration.
type aliasKey struct {
	name     string
	checking bool
}

// walkKey names one remembered walk over an event's record.
type walkKey struct {
	record *Node
	depth  int
}

// expansion remembers, for one file, what each declared type resolves to and
// how large each type's expansion is, so a type used many times is resolved
// and measured once. used is the running total of expansion bytes charged
// against the file's limit.
type expansion struct {
	file     *File
	types    map[string]*Node
	resolved map[aliasKey]resolvedAlias
	sizes    map[*Node]*typeSize
	named    map[string]*typeSize
	entries  map[*Node]int64
	walks    map[walkKey][]Diagnostic
	pending  map[string]bool
	working  map[*Node]bool
	followed int // declarations resolve has walked
	used     int64
	limit    int64
	refused  bool
}

func newExpansion(file *File) *expansion {
	return &expansion{
		file:     file,
		types:    declaredTypes(file),
		resolved: map[aliasKey]resolvedAlias{},
		sizes:    map[*Node]*typeSize{},
		named:    map[string]*typeSize{},
		entries:  map[*Node]int64{},
		walks:    map[walkKey][]Diagnostic{},
		pending:  map[string]bool{},
		working:  map[*Node]bool{},
		limit:    maxExpandedTypeChars,
	}
}

// builtinName reports whether a reference names a type of the language.
func builtinName(name string) bool {
	return builtinTypes[name] || isKeywordType(name)
}

// resolve follows a declared type's chain of references and nullable markers
// and remembers the answer for every name on the chain, so each link is walked
// once however many places use the chain. A chain that comes back to a name it
// already passed is cyclic.
func (e *expansion) resolve(name string, checking bool) resolvedAlias {
	start := aliasKey{name, checking}
	if r, ok := e.resolved[start]; ok {
		return r
	}
	type link struct {
		name      string
		nullables int
	}
	var links []link
	var end resolvedAlias
	onChain := map[string]int{}
	for {
		if r, ok := e.resolved[aliasKey{name, checking}]; ok {
			end = r
			break
		}
		if first, ok := onChain[name]; ok {
			// Every name in the loop reaches the whole loop.
			end = resolvedAlias{cyclic: true}
			for _, l := range links[first:] {
				end.nullables += l.nullables
			}
			for _, l := range links[first:] {
				e.resolved[aliasKey{l.name, checking}] = end
			}
			links = links[:first]
			break
		}
		onChain[name] = len(links)
		current := link{name: name}
		node := fullType(e.types[name])
		for node != nil && node.Kind == NodeTypeNullable {
			current.nullables++
			node = innerType(node)
		}
		links = append(links, current)
		e.followed++
		if node != nil && node.Kind == NodeTypeRef && e.types[node.Name] != nil && !(checking && builtinName(node.Name)) {
			name = node.Name
			continue
		}
		end = resolvedAlias{node: node, last: name}
		break
	}
	for i := len(links) - 1; i >= 0; i-- {
		end.nullables += links[i].nullables
		e.resolved[aliasKey{links[i].name, checking}] = end
	}
	return e.resolved[start]
}

// recordStatus classifies what a fields entry or a list element names, for the
// stream and analytics checks. A nullable marker anywhere on the way means it
// is not a record.
func (e *expansion) recordStatus(node *Node) (*Node, recordResolveStatus) {
	if node != nil && node.Kind == NodeTypeRef {
		if builtinName(node.Name) {
			return nil, recordNotRecord
		}
		if e.types[node.Name] == nil {
			return nil, recordUnknownType
		}
		r := e.resolve(node.Name, true)
		switch {
		case r.nullables > 0:
			return nil, recordNotRecord
		case r.cyclic:
			return nil, recordCyclicType
		case r.node != nil && r.node.Kind == NodeTypeRef && !builtinName(r.node.Name):
			return nil, recordUnknownType
		}
		node = r.node
	}
	if node == nil || node.Kind != NodeTypeRecord {
		return nil, recordNotRecord
	}
	return node, recordResolved
}

// typedField follows a field's type through alias chains and nullable markers,
// so cycles and unknown types are classified before the single-nullable limit
// applies to the resolved chain.
func (e *expansion) typedField(node *Node) (*Node, int, typeResolveStatus) {
	nullables := 0
	for node != nil && node.Kind == NodeTypeNullable {
		nullables++
		node = innerType(node)
	}
	if node == nil || node.Kind != NodeTypeRef || builtinName(node.Name) {
		return node, nullables, typeResolved
	}
	if e.types[node.Name] == nil {
		return node, nullables, typeUnknown
	}
	r := e.resolve(node.Name, true)
	nullables += r.nullables
	switch {
	case r.cyclic:
		return nil, nullables, typeCyclic
	case r.node != nil && r.node.Kind == NodeTypeRef && !builtinName(r.node.Name):
		return r.node, nullables, typeUnknown
	}
	return r.node, nullables, typeResolved
}

// namedSize is the remembered size of one declared type's expansion. A type
// that refers to itself has no size, so the answer is cyclic instead.
func (e *expansion) namedSize(name string) *typeSize {
	if s, ok := e.named[name]; ok {
		return s
	}
	decl := e.types[name]
	if decl == nil {
		return nil
	}
	if e.pending[name] {
		return cyclicSize
	}
	e.pending[name] = true
	s := e.size(fullType(decl))
	delete(e.pending, name)
	e.named[name] = s
	return s
}

// size is the remembered size of expanding one type expression node. A node
// reached again while it is still being measured is part of a cycle, so the
// answer is cyclic instead of another pass.
func (e *expansion) size(node *Node) *typeSize {
	if node == nil {
		return &typeSize{chars: int64(len("{type: string"))}
	}
	if s, ok := e.sizes[node]; ok {
		return s
	}
	if e.working[node] {
		return cyclicSize
	}
	e.working[node] = true
	s := e.computeSize(node)
	delete(e.working, node)
	e.sizes[node] = s
	return s
}

// computeSize walks a type expression's references and nullable markers to
// the terminal node once, then measures the expansion the terminal writes.
// Every nullable marker on the way becomes a single `, nullable: true`, the
// way the renderer writes it.
func (e *expansion) computeSize(node *Node) *typeSize {
	nullable := false
	var base *typeSize
	for {
		if node == nil {
			base = &typeSize{chars: int64(len("{type: string"))}
			break
		}
		switch node.Kind {
		case NodeTypeNullable:
			nullable = true
			node = innerType(node)
		case NodeTypeRef:
			if e.types[node.Name] == nil {
				base = &typeSize{chars: int64(len("{type: ")) + int64(len(node.Name))}
				goto done
			}
			s := e.namedSize(node.Name)
			if s.cyclic {
				return s
			}
			base = s
			goto done
		case NodeTypeRecord:
			base = e.recordSize(node)
			goto done
		case NodeTypeList:
			base = e.listSize(node)
			goto done
		default:
			base = &typeSize{chars: int64(len("{type: ")) + int64(len(node.Name))}
			goto done
		}
	}
done:
	out := *base
	if nullable && !out.nullable {
		out.nullable = true
		out.chars = addCapped(out.chars, int64(len(", nullable: true")))
	}
	return &out
}

// recordSize measures a record's expansion: its own header and closing
// brace, then every field's name and metadata.
func (e *expansion) recordSize(record *Node) *typeSize {
	m := &typeSize{chars: int64(len("{type: object, fields: {")) + 1, depth: 1}
	for index, field := range record.Children {
		fs := e.fieldSize(field)
		m.fields = addCapped(m.fields, addCapped(1, fs.fields))
		m.chars = addCapped(m.chars, int64(len(field.Name))+int64(len(": "))+fs.chars)
		if index > 0 {
			m.chars = addCapped(m.chars, int64(len(", ")))
		}
		if fs.depth+1 > m.depth {
			m.depth = fs.depth + 1
		}
		m.cyclic = m.cyclic || fs.cyclic
	}
	return m
}

// listSize measures a list's expansion. The element must resolve to a
// record, the only item the YAML form accepts; anything else is an error at
// render, so only the header's size is known here. An element that names a
// type still being measured makes the whole thing cyclic.
func (e *expansion) listSize(node *Node) *typeSize {
	element := innerType(node)
	record, name := e.elemRecord(element)
	if record == nil {
		return &typeSize{chars: int64(len("{type: list, items: {")) + 1}
	}
	if name != "" && e.pending[name] {
		return cyclicSize
	}
	body := e.size(record)
	return &typeSize{
		fields: body.fields,
		chars:  addCapped(int64(len("{type: list, items: {"))+1, body.chars-int64(len("{type: object, fields: {"))-1),
		depth:  body.depth,
		cyclic: body.cyclic,
	}
}

// fieldSize measures the whole metadata map a field writes: its type's
// expansion, then the optional marker, the default, and the closing brace.
func (e *expansion) fieldSize(field *Node) *typeSize {
	s := *e.size(fullType(field))
	s.chars = addCapped(s.chars, 1)
	if field.Optional {
		s.chars = addCapped(s.chars, int64(len(", optional: true")))
	}
	if field.Default != nil {
		if literal, err := literalYAML(e.file, field.Default); err == nil {
			s.chars = addCapped(s.chars, int64(len(", default: "))+int64(len(literal)))
		}
	}
	return &s
}

// elemRecord is the record a list element stands for, written inline or named
// through aliases, and the declaration that holds it. A nullable or cyclic
// chain stands for no record.
func (e *expansion) elemRecord(node *Node) (*Node, string) {
	name := ""
	if node != nil && node.Kind == NodeTypeRef && e.types[node.Name] != nil {
		r := e.resolve(node.Name, false)
		if r.cyclic || r.nullables > 0 {
			return nil, ""
		}
		node, name = r.node, r.last
	}
	if node == nil || node.Kind != NodeTypeRecord {
		return nil, ""
	}
	return node, name
}

// entryChars is the exact byte count the fields of one stream or analytics
// `fields:` entry write: one line per top-level field. It is remembered for
// each record, since many entries may name the same one.
func (e *expansion) entryChars(record *Node) int64 {
	if total, ok := e.entries[record]; ok {
		return total
	}
	var total int64
	for _, field := range record.Children {
		line := int64(len("      ")) + int64(len(field.Name)) + int64(len(": ")) + 1
		total = addCapped(total, addCapped(line, e.fieldSize(field).chars))
	}
	e.entries[record] = total
	return total
}

// eventFields checks one record of an analytics event. A record of known size
// reports the same wherever it is used, apart from the path in front, so it is
// walked once for each depth. A cyclic one (walked is set) depends on the way
// it was reached and is checked in place.
func (e *expansion) eventFields(file *File, record *Node, path string, depth int, visiting, walked map[*Node]bool, forRender bool, diags *[]Diagnostic) {
	if walked != nil {
		checkAnalyticsRecordFields(file, e, record, path, depth, visiting, walked, forRender, diags)
		return
	}
	key := walkKey{record: record, depth: depth}
	found, ok := e.walks[key]
	if !ok {
		checkAnalyticsRecordFields(file, e, record, "", depth, visiting, nil, forRender, &found)
		e.walks[key] = found
	}
	for _, d := range found {
		d.Path = path + d.Path
		*diags = append(*diags, d)
	}
}

// charge adds expansion bytes to the file's running total and reports
// whether the total still fits under the limit.
func (e *expansion) charge(chars int64) bool {
	e.used = addCapped(e.used, chars)
	return e.used <= e.limit
}

// expansionError is the diagnostic for a use that pushes the file's
// expanded types past the limit. It is reported at the use, the place the
// author wrote it.
func expansionError(file *File, path string, at Range) *Error {
	return &Error{
		Diagnostics: []Diagnostic{expansionDiagnostic(file, path, at)},
		Sources:     map[string]string{file.Path: file.Source},
	}
}

// expansionDiagnostic builds the diagnostic for a use that pushes the file's
// expanded types past the limit.
func expansionDiagnostic(file *File, path string, at Range) Diagnostic {
	return Diagnostic{
		Code: CodeTypeExpansionTooLarge, Severity: "error", File: file.Path,
		Path: path, Range: at,
		Message: fmt.Sprintf(
			"the types in this file expand to more than %d MiB of YAML",
			maxExpandedTypeChars>>20),
	}
}

// refusal reports the first stream or analytics use past the limit. Later uses
// are past it too and are not walked, so one diagnostic stands for them all.
func (e *expansion) refusal(file *File, path string, at Range) []Diagnostic {
	if e.refused {
		return nil
	}
	e.refused = true
	return []Diagnostic{expansionDiagnostic(file, path, at)}
}
