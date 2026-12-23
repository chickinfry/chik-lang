package chiklang

import (
	jsonv2 "encoding/json/v2"
	"fmt"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

// ToYAML renders a parsed .chik file as the YAML document that expresses the
// same declaration. The compiler already validates YAML, so this is how a
// .chik project reaches the same validators instead of growing a second copy
// of every rule.
//
// The mapping is total for the beta grammar. A construct the beta refuses is
// already reported by Parse, so a file that reaches here has no CHK0601.
//
// An entry the mapping does not know is an error, not a silent omission: a
// dropped field would compile into a project that means something else than
// the file says.
func ToYAML(file *File) ([]byte, error) {
	yaml, _, err := ToYAMLWithSourceMap(file)
	return yaml, err
}

// renderBlock writes one top-level block of the YAML document.
func renderBlock(file *File, out *yamlOut, block *Node, e *expansion) error {
	switch block.Kind {
	case NodeProjectBlock:
		return renderProject(file, out, block)
	case NodeSchemaBlock:
		return renderSchema(file, out, block)
	case NodeTypesBlock:
		// YAML describes the record at each use, without a type registry.
		return nil
	case NodeServicesBlock:
		return renderServices(file, out, block, e)
	case NodeClientsBlock:
		return renderClients(file, out, block)
	case NodeAuthBlock:
		return renderAuth(file, out, block)
	case NodeJobsBlock:
		return renderJobs(file, out, block)
	case NodeStreamsBlock:
		return renderStreams(file, out, block, e)
	case NodeAnalyticsBlock:
		return renderAnalytics(file, out, block, e)
	case NodeSurveysBlock:
		return renderSurveys(file, out, block)
	default:
		return fmt.Errorf("%s: no YAML form", block.Kind)
	}
}

// unknownEntry names a field the .chik form accepts as syntax but has no YAML
// mapping for, which is a declaration error rather than something to drop. The
// entry's own range is reported so a reader can find the line.
func unknownEntry(file *File, entry *Node) error {
	return entryError(file, entry, fmt.Sprintf("%s has no YAML form", entry.Name))
}

func entryError(file *File, entry *Node, message string) error {
	return &Error{
		Diagnostics: []Diagnostic{{
			Code: CodeConvertUnsupported, Severity: "error", File: file.Path,
			Path: entry.Path, Message: message,
			// The name alone is underlined; the value can be several lines and
			// does not need to be read to fix this.
			Range: Range{
				Start: entry.Range.Start,
				End:   Pos{Line: entry.Range.Start.Line, Column: entry.Range.Start.Column + len([]rune(entry.Name))},
			},
		}},
		Sources: map[string]string{file.Path: file.Source},
	}
}

func indent(level int) string { return strings.Repeat("  ", level) }

// scalarOf returns a node's literal text, quoted when it is a string.
func scalarOf(node *Node) (string, bool) {
	if node == nil {
		return "", false
	}
	if len(node.Tokens) == 1 {
		token := node.Tokens[0]
		switch token.Kind {
		case String:
			return fmt.Sprintf("%q", token.Text), true
		case Number:
			return token.Text, true
		}
	}
	if node.Name != "" {
		return node.Name, true
	}
	return "", false
}

// renderProject writes the project file's YAML form. The YAML places name
// under project, storage, KV, AI, vault, and capabilities at the top level, and the
// server and clients under generation, so each part is collected on its own and
// joined in that order. Writing keys as they appear would nest a key under
// whichever section the previous key opened.
func renderProject(file *File, out *yamlOut, block *Node) error {
	var project, storage, kv, ai, server, clients, vault, realtime, webPush, capabilities yamlOut
	for _, entry := range block.Children {
		switch entry.Name {
		case "name":
			if value, ok := scalarOf(child(entry, 0)); ok {
				project.printf(entry, "project.name", "  name: %s\n", value)
			}
		case "server":
			server.printf(entry, "project.server", "    language: %s\n", yamlEnumValue(child(entry, 0)))
		case "secrets":
			server.printf(entry, "project.secrets", "    secrets: %s\n", listOf(child(entry, 0)))
		case "clients":
			clients.printf(entry, "project.clients", "  clients: %s\n", quotedEnumList(child(entry, 0)))
		case "storage":
			value := child(entry, 0)
			if value == nil || value.Kind != NodeTypeRecord {
				return entryError(file, entry, "storage must be a record")
			}
			storage.write(entry, "project.storage", "storage:\n")
			for _, pair := range value.Children {
				storage.printf(pair, "project.storage."+pair.Name, "  %s: %s\n", pair.Name, yamlEnumValue(child(pair, 0)))
			}
		case "kv":
			if kv.Len() != 0 {
				return entryError(file, entry, "kv is declared twice")
			}
			value := child(entry, 0)
			if value == nil || value.Kind != NodeTypeRecord || value.Name != "" {
				return entryError(file, entry, "kv must map store names to kinds")
			}
			if len(value.Children) == 0 {
				kv.write(entry, "project.kv", "kv: {}\n")
				continue
			}
			kv.write(entry, "project.kv", "kv:\n")
			seen := map[string]bool{}
			for _, pair := range value.Children {
				if seen[pair.Name] {
					return entryError(file, pair, fmt.Sprintf("kv store %q is declared twice", pair.Name))
				}
				seen[pair.Name] = true
				kind := child(pair, 0)
				val, ok := enumValue(kind)
				if !ok || !IsEnumValue("project.kv", val) {
					return entryError(file, pair, "kv store kinds must be results or counters")
				}
				kv.printf(pair, "project.kv."+pair.Name, "  %q: %q\n", pair.Name, val)
			}
		case "ai":
			if ai.Len() != 0 {
				return entryError(file, entry, "ai is declared twice")
			}
			if err := renderAIConnections(file, &ai, entry); err != nil {
				return err
			}
		case "vault":
			val := child(entry, 0)
			if val != nil && val.Kind == NodeTypeRecord && val.Name == "" {
				vault.write(entry, "project.vault", "vault:\n")
				for _, pair := range val.Children {
					vault.printf(pair, "project.vault."+pair.Name, "  %s: %s\n", pair.Name, yamlEnumValue(child(pair, 0)))
				}
			} else if value, ok := enumValue(val); ok {
				vault.printf(entry, "project.vault", "vault: %q\n", value)
			}
		case "realtime":
			if value, ok := enumValue(child(entry, 0)); ok {
				realtime.printf(entry, "project.realtime", "realtime: %q\n", value)
			}
		case "web_push":
			literal := child(entry, 0)
			value, _ := scalarOf(literal)
			if literal == nil || literal.Kind != NodeTypeRef || (value != "true" && value != "false") {
				return entryError(file, entry, "web_push must be true or false")
			}
			if webPush.Len() != 0 {
				return entryError(file, entry, "web_push is declared twice")
			}
			webPush.printf(entry, "project.web_push", "web_push: %s\n", value)
		case "capabilities":
			// The capability map is name to reviewed identifier. The retired
			// extensions list had no author handle, so it cannot express this.
			// Capabilities sit beside project and generation in the YAML form.
			value := child(entry, 0)
			if value == nil || value.Kind != NodeTypeRecord {
				// A list has no name, and the name is what a capability needs.
				return &Error{
					Diagnostics: []Diagnostic{{
						Code: CodeConvertUnsupported, Severity: "error", File: file.Path,
						Path:    entry.Path,
						Message: "capabilities must be a name-keyed map",
						Range: Range{
							Start: entry.Range.Start,
							End:   Pos{Line: entry.Range.Start.Line, Column: entry.Range.Start.Column + len([]rune(entry.Name))},
						},
					}},
					Sources: map[string]string{file.Path: file.Source},
				}
			}
			if len(value.Children) == 0 {
				capabilities.write(entry, "project.capabilities", "capabilities: {}\n")
				continue
			}
			capabilities.write(entry, "project.capabilities", "capabilities:\n")
			seen := map[string]bool{}
			for _, pair := range value.Children {
				// The YAML decoder reports a duplicate at a line the .chik file
				// does not have, so it is refused here with the real position.
				if seen[pair.Name] {
					return &Error{
						Diagnostics: []Diagnostic{{
							Code: CodeDuplicateName, Severity: "error", File: file.Path,
							Path:    strings.TrimPrefix(entry.Path+"."+pair.Name, "."),
							Message: fmt.Sprintf("capability %q is declared twice", pair.Name),
							Range: Range{
								Start: pair.Range.Start,
								End:   Pos{Line: pair.Range.Start.Line, Column: pair.Range.Start.Column + len([]rune(pair.Name))},
							},
						}},
						Sources: map[string]string{file.Path: file.Source},
					}
				}
				if !lowerSnake.MatchString(pair.Name) {
					return &Error{
						Diagnostics: []Diagnostic{{
							Code: CodeInvalidName, Severity: "error", File: file.Path,
							Path:    strings.TrimPrefix(entry.Path+"."+pair.Name, "."),
							Message: fmt.Sprintf("capability name %q must use lower_snake_case", pair.Name),
							Range: Range{
								Start: pair.Range.Start,
								End:   Pos{Line: pair.Range.Start.Line, Column: pair.Range.Start.Column + len([]rune(pair.Name))},
							},
						}},
						Sources: map[string]string{file.Path: file.Source},
					}
				}
				seen[pair.Name] = true
				capabilities.printf(pair, "project.capabilities."+pair.Name, "  %s: %s\n", pair.Name, yamlEnumValue(child(pair, 0)))
			}
		default:
			return unknownEntry(file, entry)
		}
	}
	out.write(block, "project", "project:\n")
	out.add(&project)
	out.add(&storage)
	out.add(&kv)
	out.add(&ai)
	if server.Len() != 0 || clients.Len() != 0 {
		out.write(block, "project", "generation:\n")
		if server.Len() != 0 {
			out.write(block, "project", "  server:\n")
			out.add(&server)
		}
		out.add(&clients)
	}
	out.add(&vault)
	out.add(&realtime)
	out.add(&webPush)
	out.add(&capabilities)
	return nil
}

func renderAIConnections(file *File, out *yamlOut, entry *Node) error {
	connections := child(entry, 0)
	if connections == nil || connections.Kind != NodeTypeRecord || connections.Name != "" || len(connections.Children) == 0 {
		return entryError(file, entry, "ai must contain a named connection")
	}
	out.write(entry, "project.ai", "ai:\n")
	names := map[string]bool{}
	for _, connection := range connections.Children {
		if !lowerSnake.MatchString(connection.Name) || names[connection.Name] {
			return entryError(file, connection, "AI connection names must be unique and use lower_snake_case")
		}
		names[connection.Name] = true
		record := child(connection, 0)
		if record == nil || record.Kind != NodeTypeRecord || record.Name != "" {
			return entryError(file, connection, "AI connections must declare provider and snapshot")
		}
		values := map[string]string{}
		fields := map[string]*Node{}
		for _, field := range record.Children {
			if field.Name != "provider" && field.Name != "snapshot" {
				return unknownEntry(file, field)
			}
			value := child(field, 0)
			if values[field.Name] != "" || value == nil || len(value.Tokens) != 1 || value.Tokens[0].Kind != String || value.Tokens[0].Text == "" {
				return entryError(file, field, "AI connection fields must be nonempty strings declared once")
			}
			values[field.Name] = value.Tokens[0].Text
			fields[field.Name] = field
		}
		if len(values) != 2 {
			return entryError(file, connection, "AI connections must declare provider and snapshot")
		}
		path := "project.ai." + connection.Name
		out.printf(connection, path, "  %q:\n", connection.Name)
		out.printf(fields["provider"], path+".provider", "    provider: %q\n", values["provider"])
		out.printf(fields["snapshot"], path+".snapshot", "    snapshot: %q\n", values["snapshot"])
	}
	return nil
}

// declaredPath is a node's declaration path. The parser leaves it off some
// nodes, in which case it is the parent's path and the node's name.
func declaredPath(node *Node, parent string) string {
	if node.Path != "" {
		return node.Path
	}
	if parent == "" {
		return node.Name
	}
	return parent + "." + node.Name
}

func child(node *Node, index int) *Node {
	if node == nil || index >= len(node.Children) {
		return nil
	}
	return node.Children[index]
}

func quoteIfString(node *Node) string {
	value, ok := scalarOf(node)
	if !ok {
		return ""
	}
	return value
}

func listOf(node *Node) string {
	if node == nil {
		return "[]"
	}
	var values []string
	for _, item := range node.Children {
		values = append(values, quoteIfString(item))
	}
	return "[" + strings.Join(values, ", ") + "]"
}

func yamlEnumValue(node *Node) string {
	if value, ok := enumValue(node); ok {
		return fmt.Sprintf("%q", value)
	}
	return quoteIfString(node)
}

func quotedEnumList(node *Node) string {
	if node == nil {
		return "[]"
	}
	var values []string
	for _, item := range node.Children {
		values = append(values, yamlEnumValue(item))
	}
	return "[" + strings.Join(values, ", ") + "]"
}

func renderSchema(file *File, out *yamlOut, block *Node) error {
	if block.Name == "database" {
		return entryError(file, block, "database { ... } is no longer accepted; write databases { main { ... } }")
	}
	var main *Node
	for _, db := range block.Children {
		if db.Kind != NodeEntry || db.NameRange.End.Line == 0 {
			continue
		}
		if db.Name != "main" {
			return entryError(file, db, fmt.Sprintf("only one database (main) is supported in this project; remove %q", db.Name))
		}
		if main != nil {
			return entryError(file, db, `database "main" appears more than once`)
		}
		main = db
	}
	if main == nil {
		return entryError(file, block, "databases requires a main { ... } block")
	}
	out.write(main, "databases.main", "database:\n")
	for _, entry := range main.Children {
		switch entry.Name {
		case "profile":
			out.printf(entry, entry.Path, "  profile: %s\n", quoteIfString(child(entry, 0)))
		case "tables":
			// A nested block's children are the tables themselves.
			out.write(entry, entry.Path, "  tables:\n")
			for _, table := range entry.Children {
				if isReservedTableName(table.Name) {
					return entryError(file, table, fmt.Sprintf("table name %q is reserved", table.Name))
				}
				out.printf(table, table.Path, "    %s:\n", table.Name)
				for _, group := range table.Children {
					if group.Name == "columns" {
						out.write(group, group.Path, "      columns:\n")
						for _, column := range group.Children {
							out.printf(column, column.Path, "        %s: %s\n", column.Name, columnYAML(child(column, 0)))
						}
						continue
					}
					// primary_key is one list, but unique, foreign_keys,
					// indexes, and checks are name maps whose entries hold
					// several fields. Writing them as a block keeps the
					// structure the compiler reads; a single flow mapping
					// would drop it.
					if value := child(group, 0); value != nil && value.Kind == NodeTypeList {
						out.printf(group, group.Path, "      %s: %s\n", group.Name, listOf(value))
						continue
					}
					blockYAML(out, 3, group, table.Path)
				}
			}
		default:
			return unknownEntry(file, entry)
		}
	}
	return nil
}

// blockYAML renders a nested block entry as an indented mapping. A field with a
// single value is written inline; a field whose children are themselves
// entries is another level, so a check predicate or an index definition keeps
// its shape.
func blockYAML(out *yamlOut, level int, entry *Node, path string) {
	path = declaredPath(entry, path)
	out.printf(entry, path, "%s%s:\n", indent(level), entry.Name)
	for _, field := range entry.Children {
		value := child(field, 0)
		if value == nil {
			continue
		}
		switch value.Kind {
		case NodeTypeRef, NodeTypeList, NodeTypeRecord, NodeTypeNullable:
			out.printf(field, declaredPath(field, path), "%s%s: %s\n", indent(level+1), field.Name, inlineOf(field))
		default:
			blockYAML(out, level+1, field, path)
		}
	}
}

// inlineOf renders an entry's value as one YAML flow mapping, which is the
// shape the compiler reads for a column, key, index, or check. A list is
// rendered item by item, because the predicates under all or any are records.
func inlineOf(node *Node) string {
	if node == nil {
		return "{}"
	}
	// An entry holds its value as the first child.
	value := node
	if node.Kind == NodeEntry && len(node.Children) == 1 {
		value = node.Children[0]
	}
	switch value.Kind {
	case NodeTypeList:
		items := make([]string, 0, len(value.Children))
		for _, item := range value.Children {
			items = append(items, inlineOf(item))
		}
		return "[" + strings.Join(items, ", ") + "]"
	case NodeTypeRecord:
		var parts []string
		for _, field := range value.Children {
			parts = append(parts, fmt.Sprintf("%s: %s", field.Name, inlineOf(field)))
		}
		return "{" + strings.Join(parts, ", ") + "}"
	}
	if literal, ok := scalarOf(value); ok {
		return literal
	}
	return "{}"
}

// declaredTypes maps each named record in the file to its declaration.
func declaredTypes(file *File) map[string]*Node {
	types := map[string]*Node{}
	for _, block := range file.Root.Children {
		if block.Kind != NodeTypesBlock {
			continue
		}
		for _, decl := range block.Children {
			types[decl.Name] = decl
		}
	}
	return types
}

func renderServices(file *File, out *yamlOut, block *Node, e *expansion) error {
	out.write(block, "services", "services:\n")
	for _, service := range block.Children {
		servicePath := declaredPath(service, "services")
		out.printf(service, servicePath, "  %s:\n", service.Name)
		out.write(service, servicePath+".operations", "    operations:\n")
		for _, operation := range service.Children {
			operationPath := servicePath + "." + operation.Name
			out.printf(operation, operationPath, "      %s:\n", operation.Name)
			if operation.Internal {
				out.write(operation, operationPath, "        internal: true\n")
			}
			if operation.Public {
				out.write(operation, operationPath, "        public: true\n")
			}
			// Every parameter belongs to one input mapping. Opening it per
			// parameter would repeat the key, which YAML rejects.
			inputOpen := false
			for _, part := range operation.Children {
				switch part.Kind {
				case NodeParam:
					if !inputOpen {
						out.write(operation, operationPath, "        input:\n")
						inputOpen = true
					}
					value, err := fieldYAML(file, part, operationPath+"."+part.Name, e)
					if err != nil {
						return err
					}
					out.printf(part, operationPath+"."+part.Name, "          %s: %s\n", part.Name, value)
				case NodeOperationOneOf:
					// A group belongs to the operation, beside its input.
					out.write(part, part.Path, "        one_of:\n")
					for _, group := range part.Children {
						var members []string
						for _, token := range group.Tokens {
							// Quoted, so a field named like a YAML word such as null
							// stays a name.
							members = append(members, fmt.Sprintf("%q", token.Text))
						}
						out.printf(group, group.Path, "          %q: [%s]\n", group.Name, strings.Join(members, ", "))
					}
				case NodeOperationPrice:
					return &Error{Diagnostics: []Diagnostic{operationPriceUnavailable(part, file.Path)},
						Sources: map[string]string{file.Path: file.Source}}
				case NodeResult:
					if len(part.Children) == 0 {
						continue
					}
					out.write(part, operationPath, "        output:\n")
					for _, field := range part.Children {
						value, err := fieldYAML(file, field, operationPath+"."+field.Name, e)
						if err != nil {
							return err
						}
						out.printf(field, operationPath+"."+field.Name, "          %s: %s\n", field.Name, value)
					}
				}
			}
		}
	}
	return nil
}

// fullType returns a field or parameter's complete type expression. The
// parser appends each modifier after the element it wraps, so the last node
// is the outermost one and reading the first alone would drop every modifier.
func fullType(node *Node) *Node {
	if node == nil || len(node.Children) == 0 {
		return nil
	}
	return node.Children[len(node.Children)-1]
}

// innerType returns the type a modifier wraps: the last of its children for
// the same reason fullType takes the last of a field's.
func innerType(node *Node) *Node {
	if node == nil || len(node.Children) == 0 {
		return nil
	}
	return node.Children[len(node.Children)-1]
}

// typeError reports a construct the YAML form cannot express, at the position
// the author wrote it. Refusing here keeps a declaration that compiles as
// something narrower (a list that silently becomes its element type, for
// example) out of the project.
func typeError(file *File, node *Node, message string) error {
	return &Error{
		Diagnostics: []Diagnostic{{
			Code: CodeConvertUnsupported, Severity: "error", File: file.Path,
			Path: node.Path, Message: message, Range: node.Range,
		}},
		Sources: map[string]string{file.Path: file.Source},
	}
}

// fieldYAML renders a field's metadata: its type, then the optional marker,
// then the default. path is the field's declaration path, the one the source
// map records. The expansion's size is remembered, so it is charged against
// the file's limit before anything is written; a use that passes the limit
// is refused at this field, the place the author wrote it.
func fieldYAML(file *File, field *Node, path string, e *expansion) (string, error) {
	if e.fieldSize(field).cyclic {
		var value strings.Builder
		err := fieldYAMLLegacy(&value, file, field, e.types, map[string]bool{})
		if err != nil {
			return "", err
		}
		return value.String(), nil
	}
	if !e.charge(e.fieldSize(field).chars) {
		return "", expansionError(file, path, field.Range)
	}
	var value strings.Builder
	if err := writeFieldMeta(&value, file, field, e); err != nil {
		return "", err
	}
	return value.String(), nil
}

// writeFieldMeta writes a field's metadata map to w, from the opening brace
// to the closing one: its type, then the optional marker, then the default.
// The expansion's size is already charged by the caller, so a field written
// here is part of a document the limit allows.
func writeFieldMeta(w *strings.Builder, file *File, field *Node, e *expansion) error {
	if err := writeType(w, file, fullType(field), e); err != nil {
		return err
	}
	if field.Optional {
		w.WriteString(", optional: true")
	}
	if field.Default != nil {
		literal, err := literalYAML(file, field.Default)
		if err != nil {
			return err
		}
		w.WriteString(", default: ")
		w.WriteString(literal)
	}
	w.WriteByte('}')
	return nil
}

// fieldYAMLLegacy writes a field's metadata the way the first renderer did:
// following every reference itself with a seen set. It is kept for cyclic
// types, whose expansion has no remembered size but is refused at the point
// the walk meets a name again.
func fieldYAMLLegacy(w *strings.Builder, file *File, field *Node, types map[string]*Node, seen map[string]bool) error {
	if err := typeYAMLLegacy(w, file, fullType(field), types, seen); err != nil {
		return err
	}
	if field.Optional {
		w.WriteString(", optional: true")
	}
	if field.Default != nil {
		literal, err := literalYAML(file, field.Default)
		if err != nil {
			return err
		}
		w.WriteString(", default: ")
		w.WriteString(literal)
	}
	w.WriteByte('}')
	return nil
}

// literalYAML renders a default literal as the YAML the compiler reads.
func literalYAML(file *File, node *Node) (string, error) {
	if node.Kind != NodeDefaultLiteral || len(node.Children) != 1 {
		return "", typeError(file, node, "a default is a string, null, a list, or a record of those")
	}
	return valueYAML(file, node.Children[0])
}

// valueYAML renders one literal value: a quoted string, null, a list, or a
// record.
func valueYAML(file *File, node *Node) (string, error) {
	switch {
	case node.Kind == NodeTypeRef && len(node.Tokens) == 1:
		if node.Tokens[0].Kind == String {
			return fmt.Sprintf("%q", node.Tokens[0].Text), nil
		}
		if node.Tokens[0].Kind == Ident && node.Tokens[0].Text == "null" {
			return "null", nil
		}
	case node.Kind == NodeTypeList:
		var items []string
		for _, item := range node.Children {
			value, err := valueYAML(file, item)
			if err != nil {
				return "", err
			}
			items = append(items, value)
		}
		return "[" + strings.Join(items, ", ") + "]", nil
	case node.Kind == NodeTypeRecord && node.Name == "":
		var entries []string
		for _, entry := range node.Children {
			if len(entry.Children) != 1 {
				return "", typeError(file, entry, "a default is a string, null, a list, or a record of those")
			}
			value, err := valueYAML(file, entry.Children[0])
			if err != nil {
				return "", err
			}
			// Quoted for the same reason as a string value: null is a name here.
			entries = append(entries, fmt.Sprintf("%q: %s", entry.Name, value))
		}
		return "{" + strings.Join(entries, ", ") + "}", nil
	}
	return "", typeError(file, node, "a default is a string, null, a list, or a record of those")
}

// writeType writes a type expression as the start of a YAML field metadata
// map, without the closing brace. The field adds its optional marker and
// default after it and closes the map. References resolve against the
// remembered alias chains, so however many nullable markers a chain holds,
// the map gets one `, nullable: true`.
func writeType(w *strings.Builder, file *File, node *Node, e *expansion) error {
	nullable := false
	for {
		if node == nil {
			w.WriteString("{type: string")
			break
		}
		switch node.Kind {
		case NodeTypeNullable:
			nullable = true
			node = innerType(node)
			continue
		case NodeTypeRef:
			if e.types[node.Name] == nil {
				w.WriteString("{type: ")
				w.WriteString(node.Name)
				goto done
			}
			resolved := e.resolve(node.Name)
			if resolved.cyclic {
				return typeYAMLLegacy(w, file, node, e.types, map[string]bool{})
			}
			nullable = nullable || resolved.nullable
			node = resolved.node
			continue
		case NodeTypeList:
			if err := writeList(w, file, node, e); err != nil {
				return err
			}
			goto done
		case NodeTypeRecord:
			if err := writeRecord(w, file, node, e, "object", "fields"); err != nil {
				return err
			}
			goto done
		default:
			w.WriteString("{type: ")
			w.WriteString(node.Name)
			goto done
		}
	}
done:
	if nullable {
		w.WriteString(", nullable: true")
	}
	return nil
}

// writeList writes an object list. The item fields come from the element
// record, expanded in place when the element names a declared type.
func writeList(w *strings.Builder, file *File, node *Node, e *expansion) error {
	element := innerType(node)
	record, _ := e.elemRecord(element)
	if record == nil {
		label := "this element"
		if element != nil && element.Name != "" {
			label = element.Name
		}
		return typeError(file, node, fmt.Sprintf("a list of %s has no YAML form; the YAML surface declares object lists only, so give the element fields", label))
	}
	return writeRecord(w, file, record, e, "list", "items")
}

// writeRecord writes a record's metadata map without its closing brace: the
// type and the key, then each field of the record.
func writeRecord(w *strings.Builder, file *File, record *Node, e *expansion, kind, key string) error {
	w.WriteString("{type: ")
	w.WriteString(kind)
	w.WriteString(", ")
	w.WriteString(key)
	w.WriteString(": {")
	seenFields := map[string]bool{}
	for index, field := range record.Children {
		if seenFields[field.Name] {
			return entryError(file, field, fmt.Sprintf("field %q is declared twice", field.Name))
		}
		seenFields[field.Name] = true
		if index > 0 {
			w.WriteString(", ")
		}
		w.WriteString(field.Name)
		w.WriteString(": ")
		if err := writeFieldMeta(w, file, field, e); err != nil {
			return err
		}
	}
	w.WriteByte('}')
	return nil
}

// typeYAMLLegacy writes a type expression by following every reference
// itself, the way the first renderer did. It is kept for cyclic types: the
// seen set stops the walk where the expansion would repeat a name, and the
// refusal points at that name.
func typeYAMLLegacy(w *strings.Builder, file *File, node *Node, types map[string]*Node, seen map[string]bool) error {
	if node == nil {
		w.WriteString("{type: string")
		return nil
	}
	switch node.Kind {
	case NodeTypeNullable:
		if err := typeYAMLLegacy(w, file, innerType(node), types, seen); err != nil {
			return err
		}
		w.WriteString(", nullable: true")
		return nil
	case NodeTypeList:
		return listYAMLLegacy(w, file, node, types, seen)
	case NodeTypeRecord:
		return recordYAMLLegacy(w, file, node, types, "object", "fields", seen)
	}
	if declared := types[node.Name]; declared != nil {
		if seen[node.Name] {
			return typeError(file, node, fmt.Sprintf("cyclic type %q has no YAML form", node.Name))
		}
		seen[node.Name] = true
		defer delete(seen, node.Name)
		return typeYAMLLegacy(w, file, innerType(declared), types, seen)
	}
	w.WriteString("{type: ")
	w.WriteString(node.Name)
	return nil
}

// listYAMLLegacy is listYAML from before sizes were remembered: the element
// record resolves anew and the seen set guards the walk.
func listYAMLLegacy(w *strings.Builder, file *File, node *Node, types map[string]*Node, seen map[string]bool) error {
	element := innerType(node)
	record, name := resolveNamedRecordType(element, types)
	if record == nil {
		label := "this element"
		if element != nil && element.Name != "" {
			label = element.Name
		}
		return typeError(file, node, fmt.Sprintf("a list of %s has no YAML form; the YAML surface declares object lists only, so give the element fields", label))
	}
	if name != "" {
		if seen[name] {
			return typeError(file, node, fmt.Sprintf("cyclic type %q has no YAML form", name))
		}
		seen[name] = true
		defer delete(seen, name)
	}
	return recordYAMLLegacy(w, file, record, types, "list", "items", seen)
}

// recordYAMLLegacy is recordYAML from before sizes were remembered.
func recordYAMLLegacy(w *strings.Builder, file *File, record *Node, types map[string]*Node, kind, key string, seen map[string]bool) error {
	w.WriteString("{type: ")
	w.WriteString(kind)
	w.WriteString(", ")
	w.WriteString(key)
	w.WriteString(": {")
	seenFields := map[string]bool{}
	for index, field := range record.Children {
		if seenFields[field.Name] {
			return entryError(file, field, fmt.Sprintf("field %q is declared twice", field.Name))
		}
		seenFields[field.Name] = true
		if index > 0 {
			w.WriteString(", ")
		}
		w.WriteString(field.Name)
		w.WriteString(": ")
		if err := fieldYAMLLegacy(w, file, field, types, seen); err != nil {
			return err
		}
	}
	w.WriteByte('}')
	return nil
}

func renderClients(file *File, out *yamlOut, block *Node) error {
	out.write(block, "clients", "clients:\n")
	for _, entry := range block.Children {
		record := child(entry, 0)
		if record == nil || record.Kind != NodeTypeRecord {
			return entryError(file, entry, "client entry must be a record")
		}
		clientPath := declaredPath(entry, "clients")
		out.printf(entry, clientPath, "  %s:\n", entry.Name)
		for _, field := range record.Children {
			if field.Name == "template" || field.Name == "api" {
				out.printf(field, declaredPath(field, clientPath), "    %s: %s\n", field.Name, yamlEnumValue(child(field, 0)))
				continue
			}
			out.printf(field, declaredPath(field, clientPath), "    %s: %s\n", field.Name, inlineOf(child(field, 0)))
		}
	}
	return nil
}

func renderAuth(file *File, out *yamlOut, block *Node) error {
	out.write(block, "auth", "auth:\n")
	seen := map[string]bool{}
	for _, entry := range block.Children {
		// The auth keys the compiler knows. Anything else is refused here with a
		// position rather than handed to YAML, whose error names no line in the
		// .chik file.
		if authKeys["auth"][entry.Name] == 0 {
			return unknownEntry(file, entry)
		}
		if seen[entry.Name] {
			return entryError(file, entry, fmt.Sprintf("%s is declared twice", entry.Name))
		}
		seen[entry.Name] = true
		value := child(entry, 0)
		if entry.Name == "vendor" {
			if value == nil || value.Kind != NodeTypeRecord || value.Name != "" {
				return entryError(file, entry, "auth.vendor must be a record")
			}
			vendorSeen := map[string]bool{}
			for _, field := range value.Children {
				if authKeys["auth.vendor"][field.Name] == 0 {
					return unknownEntry(file, field)
				}
				if vendorSeen[field.Name] {
					return entryError(file, field, fmt.Sprintf("auth.vendor.%s is declared twice", field.Name))
				}
				vendorSeen[field.Name] = true
				v := child(field, 0)
				if v == nil || len(v.Tokens) != 1 || v.Tokens[0].Kind != String {
					return entryError(file, field, "auth.vendor fields must be strings")
				}
			}
			if len(value.Children) == 0 {
				return entryError(file, entry, "auth.vendor must declare name, issuer, or audience")
			}
		}
		if entry.Name == "methods" && value != nil && value.Kind == NodeTypeList {
			out.printf(entry, "auth."+entry.Name, "  %s: %s\n", entry.Name, quotedEnumList(value))
			continue
		}
		if (entry.Name == "account_linking" || entry.Name == "signup") && value != nil {
			out.printf(entry, "auth."+entry.Name, "  %s: %s\n", entry.Name, yamlEnumValue(value))
			continue
		}
		if entry.Name == "email" && value != nil && value.Kind == NodeTypeRecord && len(value.Children) != 0 {
			out.printf(entry, "auth."+entry.Name, "  %s:\n", entry.Name)
			for _, field := range value.Children {
				if field.Name == "verification" || field.Name == "transport" {
					out.printf(field, "auth.email."+field.Name, "    %s: %s\n", field.Name, yamlEnumValue(child(field, 0)))
					continue
				}
				out.printf(field, "auth.email."+field.Name, "    %s: %s\n", field.Name, inlineOf(field))
			}
			continue
		}
		if entry.Name == "rate_limits" && value != nil && value.Kind == NodeTypeRecord && len(value.Children) != 0 {
			out.printf(entry, "auth."+entry.Name, "  %s:\n", entry.Name)
			for _, field := range value.Children {
				if field.Name == "signup" {
					if sv := child(field, 0); sv != nil && sv.Kind == NodeTypeRecord {
						var parts []string
						for _, inner := range sv.Children {
							if inner.Name == "signal" {
								parts = append(parts, fmt.Sprintf("signal: %s", yamlEnumValue(child(inner, 0))))
								continue
							}
							parts = append(parts, fmt.Sprintf("%s: %s", inner.Name, inlineOf(inner)))
						}
						out.printf(field, "auth.rate_limits.signup", "    signup: {%s}\n", strings.Join(parts, ", "))
						continue
					}
					out.printf(field, "auth.rate_limits.signup", "    signup: %s\n", yamlEnumValue(child(field, 0)))
					continue
				}
				out.printf(field, "auth.rate_limits."+field.Name, "    %s: %s\n", field.Name, inlineOf(field))
			}
			continue
		}
		if value != nil && value.Kind == NodeTypeList {
			out.printf(entry, "auth."+entry.Name, "  %s: %s\n", entry.Name, listOf(value))
			continue
		}
		if value != nil && value.Kind == NodeTypeRecord && len(value.Children) != 0 {
			out.printf(entry, "auth."+entry.Name, "  %s:\n", entry.Name)
			for _, field := range value.Children {
				out.printf(field, "auth."+entry.Name+"."+field.Name, "    %s: %s\n", field.Name, inlineOf(field))
			}
			continue
		}
		if scalar, ok := scalarOf(value); ok {
			out.printf(entry, "auth."+entry.Name, "  %s: %s\n", entry.Name, scalar)
			continue
		}
		return unknownEntry(file, entry)
	}
	return nil
}

// resolveRecordType follows named type references (including aliases) until it
// reaches a record node, stopping on a cycle or an unknown/non-record type.
func resolveRecordType(node *Node, types map[string]*Node) *Node {
	record, _ := resolveNamedRecordType(node, types)
	return record
}

// resolveNamedRecordType follows named type references to a record node and
// also returns the last named declaration followed, so list rendering can
// detect cycles that pass through the resolved record.
func resolveNamedRecordType(node *Node, types map[string]*Node) (*Node, string) {
	visited := map[string]bool{}
	lastName := ""
	for node != nil && node.Kind == NodeTypeRef {
		if visited[node.Name] {
			return nil, ""
		}
		visited[node.Name] = true
		declared := types[node.Name]
		if declared == nil {
			return nil, ""
		}
		lastName = node.Name
		node = fullType(declared)
	}
	if node == nil || node.Kind != NodeTypeRecord {
		return nil, ""
	}
	return node, lastName
}

func renderStreams(file *File, out *yamlOut, block *Node, e *expansion) error {
	if diags := checkStreams(file, e, true); len(diags) != 0 {
		return &Error{Diagnostics: diags, Sources: map[string]string{file.Path: file.Source}}
	}
	if len(block.Children) == 0 {
		out.write(block, "streams", "streams: {}\n")
		return nil
	}
	out.write(block, "streams", "streams:\n")
	for _, stream := range block.Children {
		out.printf(stream, stream.Path, "  %q:\n", stream.Name)
		for _, entry := range stream.Children {
			switch entry.Name {
			case "table":
				value := child(entry, 0)
				out.printf(entry, entry.Path, "    table: %q\n", value.Tokens[0].Text)
			case "partition_by":
				list := child(entry, 0)
				items := make([]string, 0, len(list.Children))
				for _, item := range list.Children {
					items = append(items, fmt.Sprintf("%q", item.Tokens[0].Text))
				}
				out.printf(entry, entry.Path, "    partition_by: [%s]\n", strings.Join(items, ", "))
			case "retention_days":
				value := child(entry, 0)
				days, _ := strconv.Atoi(value.Tokens[0].Text)
				out.printf(entry, entry.Path, "    retention_days: %d\n", days)
			case "fields":
				record, _ := e.elemRecord(fullType(entry))
				out.write(entry, entry.Path, "    fields:\n")
				for _, field := range record.Children {
					var value strings.Builder
					if err := writeFieldMeta(&value, file, field, e); err != nil {
						return err
					}
					out.printf(field, field.Path, "      %s: %s\n", field.Name, value.String())
				}
			}
		}
	}
	return nil
}

func renderAnalytics(file *File, out *yamlOut, block *Node, e *expansion) error {
	if diags := checkAnalytics(file, e, true); len(diags) != 0 {
		return &Error{Diagnostics: diags, Sources: map[string]string{file.Path: file.Source}}
	}
	var collectionSection, eventsSection *Node
	for _, section := range block.Children {
		switch section.Name {
		case "collection":
			collectionSection = section
		case "events":
			eventsSection = section
		}
	}
	if collectionSection != nil {
		if len(collectionSection.Children) == 0 {
			out.write(collectionSection, collectionSection.Path, "collection: {}\n")
		} else {
			out.write(collectionSection, collectionSection.Path, "collection:\n")
			for _, entry := range collectionSection.Children {
				switch entry.Name {
				case "events":
					v, _ := boolValue(child(entry, 0))
					out.printf(entry, entry.Path, "  events: %t\n", v)
				case "consent":
					v, _ := enumValue(child(entry, 0))
					out.printf(entry, entry.Path, "  consent: %q\n", v)
				}
			}
		}
	}
	if eventsSection == nil {
		if collectionSection == nil {
			out.write(block, "events", "events: {}\n")
		}
		return nil
	}
	if len(eventsSection.Children) == 0 {
		out.write(eventsSection, eventsSection.Path, "events: {}\n")
		return nil
	}
	out.write(eventsSection, eventsSection.Path, "events:\n")
	for _, event := range eventsSection.Children {
		out.printf(event, event.Path, "  %q:\n", event.Name)
		for _, entry := range event.Children {
			switch entry.Name {
			case "from":
				items, _ := stringListValues(child(entry, 0))
				quoted := make([]string, 0, len(items))
				for _, item := range items {
					quoted = append(quoted, fmt.Sprintf("%q", item))
				}
				out.printf(entry, entry.Path, "    from: [%s]\n", strings.Join(quoted, ", "))
			case "fields":
				record, _ := e.elemRecord(fullType(entry))
				out.write(entry, entry.Path, "    fields:\n")
				for _, field := range record.Children {
					var value strings.Builder
					if err := writeFieldMeta(&value, file, field, e); err != nil {
						return err
					}
					out.printf(field, field.Path, "      %s: %s\n", field.Name, value.String())
				}
			}
		}
	}
	return nil
}

func renderSurveys(file *File, out *yamlOut, block *Node) error {
	if diags := checkSurveys(file); len(diags) != 0 {
		return &Error{Diagnostics: diags, Sources: map[string]string{file.Path: file.Source}}
	}
	if len(block.Children) == 0 {
		out.write(block, "surveys", "surveys: {}\n")
		return nil
	}
	out.write(block, "surveys", "surveys:\n")
	for _, survey := range block.Children {
		out.printf(survey, survey.Path, "  %q:\n", survey.Name)
		for _, entry := range survey.Children {
			if entry.Name != "questions" {
				out.printf(entry, entry.Path, "    %s: %s\n", entry.Name, surveyYAML(child(entry, 0)))
				continue
			}
			out.write(entry, entry.Path, "    questions:\n")
			for _, question := range entry.Children {
				out.printf(question, question.Path, "      %q:\n", question.Name)
				for _, setting := range question.Children {
					out.printf(setting, setting.Path, "        %s: %s\n", setting.Name, surveyYAML(child(setting, 0)))
				}
			}
		}
	}
	return nil
}

// surveyYAML writes a checked survey value as a YAML flow value.
func surveyYAML(node *Node) string {
	if node == nil {
		return "null"
	}
	switch node.Kind {
	case NodeTypeList:
		items := make([]string, 0, len(node.Children))
		for _, item := range node.Children {
			items = append(items, surveyYAML(item))
		}
		return "[" + strings.Join(items, ", ") + "]"
	case NodeTypeRecord:
		fields := make([]string, 0, len(node.Children))
		for _, field := range node.Children {
			fields = append(fields, fmt.Sprintf("%q: %s", field.Name, surveyYAML(child(field, 0))))
		}
		return "{" + strings.Join(fields, ", ") + "}"
	}
	if value, ok := stringValue(node); ok {
		return fmt.Sprintf("%q", value)
	}
	return node.Name
}

// columnYAML renders one column's metadata as a flow mapping.
func columnYAML(node *Node) string {
	if node == nil {
		return "{}"
	}
	var parts []string
	for _, field := range node.Children {
		parts = append(parts, fmt.Sprintf("%s: %s", field.Name, inlineOf(field)))
	}
	return "{" + strings.Join(parts, ", ") + "}"
}

// jobNumberKeys maps each whole-number job key to its smallest and largest value.
var jobNumberKeys = map[string][2]int{
	"timeout_seconds":    {1, 600},
	"retries":            {0, 10},
	"checkin_margin":     {1, 40_320},
	"failure_threshold":  {1, 720},
	"recovery_threshold": {1, 720},
}

// renderJobs writes the jobs block's YAML form: every job nested under one jobs
// key, holding the keys the author wrote in that order. Defaults are left out,
// because the compiler owns them.
//
// A job is checked while it is written, so a broken rule is refused at its key
// instead of compiling into a schedule that means something else. Only what
// this file says can be checked here. Whether the operation exists and is
// server-only, the cron grammar, and the time zone database are known when the
// whole project is compiled, so the compiler checks those from the YAML.
func renderJobs(file *File, out *yamlOut, block *Node) error {
	jobs := 0
	names := map[string]bool{}
	for _, job := range block.Children {
		if job.Kind != NodeJob {
			continue
		}
		if !lowerSnake.MatchString(job.Name) {
			return entryError(file, job, "job names use lower_snake_case")
		}
		if names[job.Name] {
			return entryError(file, job, fmt.Sprintf("job %q is declared twice", job.Name))
		}
		names[job.Name] = true
		if jobs == 0 {
			out.write(block, "jobs", "jobs:\n")
		}
		jobs++
		out.printf(job, job.Path, "  %q:\n", job.Name)
		if err := renderJob(file, out, job); err != nil {
			return err
		}
	}
	if jobs == 0 {
		out.write(block, "jobs", "jobs: {}\n")
	}
	return nil
}

// renderJob writes one job's keys and refuses a value that breaks its rule.
func renderJob(file *File, out *yamlOut, job *Node) error {
	keys := map[string]bool{}
	for _, entry := range job.Children {
		if keys[entry.Name] {
			return entryError(file, entry, entry.Name+" is declared twice")
		}
		keys[entry.Name] = true
		value := child(entry, 0)
		switch entry.Name {
		case "operation", "time_zone":
			text, ok := stringText(value)
			if !ok {
				return entryError(file, entry, entry.Name+" must be a string")
			}
			if entry.Name == "operation" && !qualifiedOperation(text) {
				return entryError(file, entry, `operation must name an operation as "service.operation"`)
			}
			out.printf(entry, entry.Path, "    %s: %q\n", entry.Name, text)
		case "input":
			if value == nil || value.Kind != NodeTypeRecord || value.Name != "" {
				return entryError(file, entry, "input must be a mapping")
			}
			var input strings.Builder
			if !jobInput(&input, value) {
				return entryError(file, entry, "input must hold only strings, numbers, booleans, null, lists, and mappings")
			}
			// The compiler measures the input as the JSON it stores (compiler/jobs.go
			// marshals the decoded mapping and refuses more than 4 MiB), so this
			// limit must count the same bytes. The YAML spelling adds a space after
			// each colon and quotes differently, which would refuse an input the
			// compiler accepts exactly at the limit.
			decoded, ok := jobInputValue(value)
			if !ok {
				return entryError(file, entry, "input must hold only strings, numbers, booleans, null, lists, and mappings")
			}
			encoded, err := jsonv2.Marshal(decoded)
			if err != nil || len(encoded) > 4<<20 {
				return entryError(file, entry, "input must be no larger than 4 MiB")
			}
			out.printf(entry, entry.Path, "    input: %s\n", input.String())
		case "schedule":
			if value == nil || value.Kind != NodeTypeRecord || value.Name != "" {
				return entryError(file, entry, "schedule must be a record with one cron or preset")
			}
			if err := renderSchedule(file, out, entry, value); err != nil {
				return err
			}
		default:
			bounds, known := jobNumberKeys[entry.Name]
			if !known {
				return unknownEntry(file, entry)
			}
			amount, ok := jobNumber(value)
			if !ok || amount < bounds[0] || amount > bounds[1] {
				return entryError(file, entry, fmt.Sprintf("%s must be a whole number between %d and %d", entry.Name, bounds[0], bounds[1]))
			}
			out.printf(entry, entry.Path, "    %s: %d\n", entry.Name, amount)
		}
	}
	for _, name := range []string{"operation", "schedule"} {
		if !keys[name] {
			return entryError(file, job, "a job needs "+name)
		}
	}
	return nil
}

// renderSchedule writes a schedule as exactly one of a cron expression or a
// preset. A cron expression keeps five fields, so no two runs start less than a
// minute apart, and it holds neither a CRON_TZ= prefix nor an @ descriptor:
// time_zone names the zone and a preset names the descriptor.
func renderSchedule(file *File, out *yamlOut, entry *Node, record *Node) error {
	var cron, preset *Node
	for _, field := range record.Children {
		if field.Name != "cron" && field.Name != "preset" {
			return unknownEntry(file, field)
		}
		if field.Name == "cron" {
			if cron != nil {
				return entryError(file, field, "cron is declared twice")
			}
			cron = field
			continue
		}
		if preset != nil {
			return entryError(file, field, "preset is declared twice")
		}
		preset = field
	}
	// Neither or both leaves the schedule without one meaning.
	if (cron == nil) == (preset == nil) {
		return entryError(file, entry, "schedule must specify exactly one of cron or preset")
	}
	if preset != nil {
		if diag := checkEnumValue("jobs.schedule.preset", "preset", preset.Path, child(preset, 0)); diag != nil {
			return &Error{Diagnostics: []Diagnostic{*diag}, Sources: map[string]string{file.Path: file.Source}}
		}
		name, _ := enumValue(child(preset, 0))
		out.printf(preset, entry.Path+".preset", "    schedule: {preset: %q}\n", name)
		return nil
	}
	expression, ok := stringText(child(cron, 0))
	if !ok {
		return entryError(file, cron, "cron must be a string")
	}
	if len(strings.Fields(expression)) != 5 || strings.ContainsAny(expression, "=@") {
		return entryError(file, cron, "cron must contain five fields with a one-minute minimum interval")
	}
	out.printf(cron, entry.Path+".cron", "    schedule: {cron: %q}\n", strings.Join(strings.Fields(expression), " "))
	return nil
}

// qualifiedOperation reports whether text names an operation as service.operation.
func qualifiedOperation(text string) bool {
	service, name, qualified := strings.Cut(text, ".")
	return qualified && lowerSnake.MatchString(service) && lowerSnake.MatchString(name)
}

// stringText returns the text of a value that is one string literal.
func stringText(node *Node) (string, bool) {
	if node == nil || node.Kind != NodeTypeRef || len(node.Tokens) != 1 || node.Tokens[0].Kind != String {
		return "", false
	}
	return node.Tokens[0].Text, true
}

// jobNumber reads a value that is one whole number written in base ten, so a
// leading zero keeps its place value instead of the octal one YAML gives it.
func jobNumber(node *Node) (int, bool) {
	if node == nil || node.Kind != NodeTypeRef || len(node.Tokens) != 1 || node.Tokens[0].Kind != Number {
		return 0, false
	}
	value, err := strconv.Atoi(node.Tokens[0].Text)
	return value, err == nil
}

// jobInput writes a job input as one YAML flow mapping of JSON values. A bare
// word is the string it spells, except for true, false, and null, and every
// string is quoted, so the YAML reader cannot take a value for another type.
// It reports false for a value with no such form, such as a repeated key.
func jobInput(out *strings.Builder, node *Node) bool {
	if node == nil {
		return false
	}
	switch node.Kind {
	case NodeTypeRecord:
		if node.Name != "" {
			return false
		}
		keys := map[string]bool{}
		out.WriteString("{")
		for index, entry := range node.Children {
			if entry.Kind != NodeEntry || keys[entry.Name] {
				return false
			}
			keys[entry.Name] = true
			if index > 0 {
				out.WriteString(", ")
			}
			fmt.Fprintf(out, "%q: ", entry.Name)
			if !jobInput(out, child(entry, 0)) {
				return false
			}
		}
		out.WriteString("}")
		return true
	case NodeTypeList:
		out.WriteString("[")
		for index, item := range node.Children {
			if index > 0 {
				out.WriteString(", ")
			}
			if !jobInput(out, item) {
				return false
			}
		}
		out.WriteString("]")
		return true
	case NodeTypeRef:
		if len(node.Tokens) == 0 {
			return false
		}
		token := node.Tokens[0]
		if len(node.Tokens) > 1 {
			if token.Kind == Ident && node.Name != "" {
				fmt.Fprintf(out, "%q", node.Name)
				return true
			}
			return false
		}
		switch token.Kind {
		case String:
			fmt.Fprintf(out, "%q", token.Text)
		case Number:
			return jobInputNumber(out, token.Text)
		case Ident:
			switch token.Text {
			case "true", "false", "null":
				out.WriteString(token.Text)
			default:
				fmt.Fprintf(out, "%q", token.Text)
			}
		default:
			return false
		}
		return true
	}
	return false
}

// jobInputValue decodes the YAML spelling jobInput wrote back into a value,
// so the size limit counts the bytes the compiler stores after its own
// decode and JSON marshal (compiler/jobs.go), not the YAML text.
func jobInputValue(node *Node) (any, bool) {
	var rendered strings.Builder
	if !jobInput(&rendered, node) {
		return nil, false
	}
	var decoded any
	if err := yaml.Unmarshal([]byte(rendered.String()), &decoded); err != nil {
		return nil, false
	}
	return decoded, true
}

// jobInputNumber writes an input number in base ten. An integer stays exact, so
// one too large for 64 bits is refused rather than rounded. A decimal is
// written without an exponent, which the lexer has no token for, and keeps a
// fraction digit so the reader still sees a decimal.
func jobInputNumber(out *strings.Builder, text string) bool {
	if !strings.Contains(text, ".") {
		value, err := strconv.ParseInt(text, 10, 64)
		if err != nil {
			return false
		}
		fmt.Fprintf(out, "%d", value)
		return true
	}
	value, err := strconv.ParseFloat(text, 64)
	if err != nil {
		return false
	}
	decimal := strconv.FormatFloat(value, 'f', -1, 64)
	if !strings.Contains(decimal, ".") {
		decimal += ".0"
	}
	out.WriteString(decimal)
	return true
}
