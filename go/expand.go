package chiklang

import "fmt"

// maxExpandedTypeChars bounds the bytes of YAML written while expanding
// types for one file. YAML describes a record at every use, so two types
// that each hold the next one twice double the result at every level. The
// limit is set by an ordinary large project rather than by the examples in
// this repository, which expand to a few kilobytes at most: a thousand
// operations that each take and return a type of a hundred fields reach
// about 4 MiB without any type reused inside another.
const maxExpandedTypeChars int64 = 16 << 20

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
// references and nullable markers. node is the terminal: a record, a list,
// or a reference that declares nothing (builtin, keyword, or unknown).
type resolvedAlias struct {
	node     *Node
	nullable bool
	cyclic   bool
}

// elemResult remembers resolveNamedRecordType's answer for one element node.
type elemResult struct {
	record *Node
	name   string
}

// expansion remembers, for one file, what each declared type resolves to and
// how large each type's expansion is, so a type used many times is resolved
// and measured once. used is the running total of expansion bytes charged
// against the file's limit.
type expansion struct {
	file     *File
	types    map[string]*Node
	resolved map[string]resolvedAlias
	elems    map[*Node]elemResult
	sizes    map[*Node]*typeSize
	named    map[string]*typeSize
	pending  map[string]bool
	working  map[*Node]bool
	diags    map[diagKey][]Diagnostic
	used     int64
	limit    int64
}

func newExpansion(file *File) *expansion {
	return &expansion{
		file:     file,
		types:    declaredTypes(file),
		resolved: map[string]resolvedAlias{},
		elems:    map[*Node]elemResult{},
		sizes:    map[*Node]*typeSize{},
		named:    map[string]*typeSize{},
		pending:  map[string]bool{},
		working:  map[*Node]bool{},
		limit:    maxExpandedTypeChars,
	}
}

// resolve follows a declared type's chain of references and nullable markers
// once, remembering the terminal node and whether any link was nullable. A
// chain that comes back to a name it already used is cyclic.
func (e *expansion) resolve(name string) resolvedAlias {
	if r, ok := e.resolved[name]; ok {
		return r
	}
	var r resolvedAlias
	node := fullType(e.types[name])
	seen := map[string]bool{name: true}
	for node != nil {
		switch node.Kind {
		case NodeTypeNullable:
			r.nullable = true
			node = innerType(node)
		case NodeTypeRef:
			declared := e.types[node.Name]
			if declared == nil {
				r.node = node
				goto done
			}
			if seen[node.Name] {
				r.cyclic = true
				goto done
			}
			seen[node.Name] = true
			if rr, ok := e.resolved[node.Name]; ok {
				r.nullable = r.nullable || rr.nullable
				r.cyclic = rr.cyclic
				r.node = rr.node
				goto done
			}
			node = fullType(declared)
		default:
			r.node = node
			goto done
		}
	}
done:
	e.resolved[name] = r
	return r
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

// elemRecord resolves a list element node to the record it names, once per
// node, keeping resolveNamedRecordType's answer and the name it followed
// last so the renderer's cyclic check still sees it.
func (e *expansion) elemRecord(node *Node) (*Node, string) {
	if r, ok := e.elems[node]; ok {
		return r.record, r.name
	}
	record, name := resolveNamedRecordType(node, e.types)
	e.elems[node] = elemResult{record: record, name: name}
	return record, name
}

// entryChars is the exact byte count the fields of one stream or analytics
// `fields:` entry write: one line per top-level field.
func (e *expansion) entryChars(record *Node) int64 {
	var total int64
	for _, field := range record.Children {
		total += int64(len("      ")) + int64(len(field.Name)) + int64(len(": ")) + e.fieldSize(field).chars + 1
	}
	return total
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

// diagKey identifies one cached field-check result: the record walked, the
// walk's mode and depth, and for a stream whether the record is the stream's
// own fields (the envelope names are reserved only there).
type diagKey struct {
	node      *Node
	forRender bool
	top       bool
	stream    bool
	depth     int
}

// checkRecord returns the diagnostics one occurrence of record produces
// under the stream or analytics field rules at the given nesting depth, with
// paths relative to the record's use. It is called only for records whose
// expansion is not cyclic — cycles keep the old walk, where the refusal
// depends on the path taken — so the result depends on the record and the
// depth alone and is computed once for each pair.
func (e *expansion) checkRecord(file *File, record *Node, forRender, top, stream bool, depth int) []Diagnostic {
	if depth > maxStreamFieldDepth {
		return []Diagnostic{{
			Code: CodeOutsideBeta, Severity: "error", File: file.Path,
			Path: "", Range: record.Range,
			Message: fmt.Sprintf("nesting depth exceeds %d", maxStreamFieldDepth),
		}}
	}
	key := diagKey{node: record, forRender: forRender, top: top, stream: stream, depth: depth}
	if cached, ok := e.diags[key]; ok {
		return cached
	}
	var diags []Diagnostic
	report := func(code, path string, at Range, message string) {
		diags = append(diags, Diagnostic{
			Code: code, Severity: "error", File: file.Path,
			Path: path, Range: at, Message: message,
		})
	}
	if len(record.Children) == 0 {
		report(CodeEmptyRecord, "", record.Range, "must declare at least one field")
	}
	label := "analytics event"
	scalars := analyticsScalarTypes
	if stream {
		label = "stream"
		scalars = streamScalarTypes
	}
	visiting := map[*Node]bool{record: true}
	seen := map[string]bool{}
	for _, field := range record.Children {
		fieldPath := "." + field.Name
		if seen[field.Name] {
			if stream {
				report(CodeDuplicateName, fieldPath, field.Range, fmt.Sprintf("field %q is declared twice", field.Name))
			} else {
				report(CodeDuplicateName, fieldPath, field.Range, "field "+field.Name+" is declared twice")
			}
		}
		seen[field.Name] = true
		if stream {
			if !lowerSnake.MatchString(field.Name) || len(field.Name) > 32 {
				report(CodeInvalidName, fieldPath, field.Range, fmt.Sprintf("field name %q must be a lower_snake_case identifier of at most 32 characters", field.Name))
			} else if isReservedStreamIdent(field.Name) {
				report(CodeReservedName, fieldPath, field.Range, fmt.Sprintf("field name %q is reserved", field.Name))
			} else if top && reservedStreamEnvelopeFields[field.Name] {
				report(CodeReservedName, fieldPath, field.Range, fmt.Sprintf("field name %q is reserved for the stream envelope", field.Name))
			}
			if field.Default != nil {
				report(CodeInvalidModifier, fieldPath, field.Default.Range, "default values are not allowed on stream fields")
			}
		} else {
			if !lowerSnake.MatchString(field.Name) {
				report(CodeInvalidName, fieldPath, field.Range, fmt.Sprintf("field name %q must be a lower_snake_case identifier", field.Name))
			}
			if field.Default != nil {
				report(CodeInvalidModifier, fieldPath, field.Default.Range, "default values are not allowed on analytics event fields")
			}
		}
		checkTypedFieldType(
			file,
			e.types,
			fullType(field),
			fieldPath,
			label,
			scalars,
			visiting,
			func(nested *Node, nestedPath string) {
				for _, d := range e.checkRecord(file, nested, forRender, false, stream, depth+1) {
					report(d.Code, nestedPath+d.Path, d.Range, d.Message)
				}
			},
			forRender,
			&diags,
		)
	}
	if e.diags == nil {
		e.diags = map[diagKey][]Diagnostic{}
	}
	e.diags[key] = diags
	return diags
}
