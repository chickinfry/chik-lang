package chiklang

import (
	"encoding/json/v2"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Convert turns one YAML declaration into the .chik source that expresses the
// same declaration. It refuses, with CHK0501, anything it cannot express
// without loss rather than guessing.
//
// The input is the YAML document for a single role file, so the caller decides
// which file it read.
func Convert(role string, data []byte) (string, []Diagnostic) {
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil {
		return "", []Diagnostic{{Code: CodeConvertUnsupported, Severity: "error", Message: err.Error()}}
	}
	if len(root.Content) != 1 || root.Content[0].Kind != yaml.MappingNode {
		return "", []Diagnostic{{Code: CodeConvertUnsupported, Severity: "error", Message: "the document is not a mapping"}}
	}
	mapping := root.Content[0]
	if role == "extensions" {
		return "", []Diagnostic{{
			Code: CodeConvertUnsupported, Severity: "error",
			Message: "extensions.yml is retired; use ConvertExtensions to move it into project.chik",
		}}
	}
	if refusals := checkConvertible(role, mapping, data); len(refusals) != 0 {
		diagnostics := make([]Diagnostic, 0, len(refusals))
		for _, r := range refusals {
			diagnostics = append(diagnostics, Diagnostic{
				Code: CodeConvertUnsupported, Severity: "error", Path: r.path, Message: r.message,
				Range: r.span,
			})
		}
		return "", diagnostics
	}
	// The converter writes the grammar's structure; the formatter then applies
	// the canonical layout, so a converted file is already what chik fmt would
	// produce and never carries a semicolon the formatter would drop.
	text, diagnostics := convertRole(role, mapping)
	if len(diagnostics) != 0 {
		return text, diagnostics
	}
	// A comment above the first key is attached to the document node, not to
	// the mapping, so it is carried over separately.
	if head := commentLines(&root, ""); head != "" {
		text = head + text
	}
	file := Parse("chik/"+role+".chik", text)
	if len(file.Diagnostics) != 0 {
		return "", []Diagnostic{{
			Code: CodeConvertUnsupported, Severity: "error",
			Message: "cannot express the declaration as .chik: " + file.Diagnostics[0].Message,
		}}
	}
	return Format(file), nil
}

func convertRole(role string, mapping *yaml.Node) (string, []Diagnostic) {
	switch role {
	case "project":
		return convertProject(mapping)
	case "api":
		return convertAPI(mapping)
	case "schema":
		return convertSchema(mapping)
	case "auth":
		return convertAuth(mapping)
	case "clients":
		return convertClients(mapping)
	case "streams":
		text, diags := convertStreams(mapping)
		return validateConvertedRole("streams", text, diags)
	case "analytics":
		text, diags := convertAnalytics(mapping)
		return validateConvertedRole("analytics", text, diags)
	case "surveys":
		text, diags := convertSurveys(mapping)
		return validateConvertedRole("surveys", text, diags)
	}
	return "", []Diagnostic{{
		Code: CodeConvertUnsupported, Severity: "error",
		Message: fmt.Sprintf("converting %s is not implemented yet", role),
	}}
}

// pair is one key and value in document order.
type pair struct {
	name string
	node *yaml.Node
	// key is the mapping key, where YAML attaches a comment written above
	// the entry.
	key *yaml.Node
}

// pairs lists a mapping's entries in the order the author wrote them, which is
// the order the converted file keeps.
func pairs(node *yaml.Node) []pair {
	if node == nil || node.Kind != yaml.MappingNode {
		return nil
	}
	result := make([]pair, 0, len(node.Content)/2)
	for index := 0; index+1 < len(node.Content); index += 2 {
		result = append(result, pair{name: node.Content[index].Value, node: node.Content[index+1], key: node.Content[index]})
	}
	return result
}

func fields(node *yaml.Node) map[string]*yaml.Node {
	result := map[string]*yaml.Node{}
	for _, entry := range pairs(node) {
		result[entry.name] = entry.node
	}
	return result
}

func scalar(node *yaml.Node) (string, bool) {
	if node == nil || node.Kind != yaml.ScalarNode || node.Tag == "!!null" {
		return "", false
	}
	return node.Value, true
}

// literal renders a scalar the way .chik writes it: a string is quoted, a
// boolean and a number stay bare, and a null is absent.
func literal(node *yaml.Node) (string, bool) {
	value, ok := scalar(node)
	if !ok {
		return "", false
	}
	switch node.Tag {
	case "!!int":
		// A whole number is written in base ten, because its YAML spelling can
		// be hexadecimal, octal, or signed and the .chik lexer reads none of those.
		var signed int64
		if err := node.Decode(&signed); err == nil {
			return strconv.FormatInt(signed, 10), true
		}
		var unsigned uint64
		if err := node.Decode(&unsigned); err == nil {
			return strconv.FormatUint(unsigned, 10), true
		}
		return value, true
	case "!!bool", "!!float":
		return value, true
	}
	return fmt.Sprintf("%q", value), true
}

func convertProject(mapping *yaml.Node) (string, []Diagnostic) {
	var out strings.Builder
	top := make(map[string]pair)
	for _, entry := range pairs(mapping) {
		top[entry.name] = entry
	}
	out.WriteString(commentFor(mapping, "project", ""))
	out.WriteString("project {\n")
	if project := fields(top["project"].node); project != nil {
		out.WriteString(commentFor(top["project"].node, "name", "  "))
		if name, ok := scalar(project["name"]); ok {
			fmt.Fprintf(&out, "  name: %q\n", name)
		}
	}
	out.WriteString(commentFor(mapping, "generation", "  "))
	if generation := fields(top["generation"].node); generation != nil {
		out.WriteString(commentFor(top["generation"].node, "server", "  "))
		if server := fields(generation["server"]); server != nil {
			out.WriteString(commentFor(generation["server"], "language", "    "))
			if language, ok := scalar(server["language"]); ok {
				fmt.Fprintf(&out, "  server: %s\n", language)
			}
			out.WriteString(commentFor(generation["server"], "secrets", "  "))
			if secrets := server["secrets"]; secrets != nil && secrets.Kind == yaml.SequenceNode {
				fmt.Fprintf(&out, "  secrets: %s\n", quoteList(secrets))
			}
		}
		out.WriteString(commentFor(top["generation"].node, "clients", "  "))
		if clients := generation["clients"]; clients != nil && clients.Kind == yaml.SequenceNode {
			fmt.Fprintf(&out, "  clients: %s\n", bareList(clients))
		}
	}
	out.WriteString(commentFor(mapping, "storage", "  "))
	if storage := top["storage"].node; storage != nil && storage.Kind == yaml.MappingNode {
		var names []string
		for _, entry := range pairs(storage) {
			names = append(names, fmt.Sprintf("%s: %s", entry.name, entry.node.Value))
		}
		if len(names) != 0 {
			fmt.Fprintf(&out, "  storage: { %s }\n", strings.Join(names, ", "))
		}
	}
	if diagnostic := writeProjectEntry(&out, top["kv"], "", "  ", true); diagnostic != nil {
		return "", []Diagnostic{*diagnostic}
	}
	if diagnostic := writeProjectEntry(&out, top["ai"], "", "  ", false); diagnostic != nil {
		return "", []Diagnostic{*diagnostic}
	}
	out.WriteString(commentFor(mapping, "vault", "  "))
	if vaultNode := top["vault"].node; vaultNode != nil {
		if vaultNode.Kind == yaml.MappingNode {
			var names []string
			for _, entry := range pairs(vaultNode) {
				names = append(names, fmt.Sprintf("%s: %s", entry.name, entry.node.Value))
			}
			if len(names) != 0 {
				fmt.Fprintf(&out, "  vault: { %s }\n", strings.Join(names, ", "))
			}
		} else if vault, ok := scalar(vaultNode); ok && vault != "" {
			fmt.Fprintf(&out, "  vault: %s\n", vault)
		}
	}
	// realtime is a project key in .chik. In YAML it sits beside project, so a
	// reader comparing the two files sees the same setting under the same name.
	out.WriteString(commentFor(mapping, "realtime", "  "))
	if realtime, ok := scalar(top["realtime"].node); ok && realtime != "" {
		fmt.Fprintf(&out, "  realtime: %s\n", realtime)
	}
	out.WriteString(commentFor(mapping, "web_push", "  "))
	if node := top["web_push"].node; node != nil {
		var value bool
		if err := node.Decode(&value); err != nil {
			return "", []Diagnostic{{Code: CodeConvertUnsupported, Severity: "error", Path: "web_push", Message: "web_push must be true or false"}}
		}
		fmt.Fprintf(&out, "  web_push: %t\n", value)
	}
	if diagnostic := writeProjectEntry(&out, top["capabilities"], "", "  ", true); diagnostic != nil {
		return "", []Diagnostic{*diagnostic}
	}
	out.WriteString("}\n")
	return out.String(), nil
}

// writeProjectEntry writes a validated project mapping or string field. YAML
// attaches a comment after a block key to the key, and one after a flow value
// to the value. A .chik mapping has a place for each on its opening and closing lines.
func writeProjectEntry(out *strings.Builder, entry pair, parent, indent string, bareValues bool) *Diagnostic {
	if entry.node == nil {
		return nil
	}
	path, comma := entry.name, ""
	if parent != "" {
		path, comma = parent+"."+entry.name, ","
	}
	out.WriteString(commentLines(entry.key, indent))
	if entry.node.Kind == yaml.MappingNode {
		inner := indent + "  "
		fmt.Fprintf(out, "%s%s: {%s\n", indent, entry.name, trailingComment(entry.key))
		out.WriteString(commentLines(entry.node, inner))
		for _, child := range pairs(entry.node) {
			if diagnostic := writeProjectEntry(out, child, path, inner, bareValues); diagnostic != nil {
				return diagnostic
			}
		}
		out.WriteString(footComments(entry.node, inner))
		fmt.Fprintf(out, "%s}%s%s\n", indent, comma, trailingComment(entry.node))
		out.WriteString(footComments(entry.key, indent))
		return nil
	}
	if comment := trailingComment(entry.key); comment != "" {
		out.WriteString(indent + strings.TrimPrefix(comment, " ") + "\n")
	}
	out.WriteString(commentLines(entry.node, indent))
	var value string
	if bareValues {
		value = entry.node.Value
	} else {
		encoded, err := json.Marshal(entry.node.Value)
		if err != nil {
			return &Diagnostic{
				Code: CodeConvertUnsupported, Severity: "error", Path: path,
				Message: "cannot quote the project field: " + err.Error(),
			}
		}
		value = string(encoded)
	}
	fmt.Fprintf(out, "%s%s: %s%s%s\n", indent, entry.name, value, comma, trailingComment(entry.node))
	out.WriteString(footComments(entry.key, indent))
	out.WriteString(footComments(entry.node, indent))
	return nil
}

func bareList(node *yaml.Node) string {
	values := make([]string, 0, len(node.Content))
	for _, item := range node.Content {
		if value, ok := scalar(item); ok {
			values = append(values, value)
		} else {
			values = append(values, inlineValue(item))
		}
	}
	return "[" + strings.Join(values, ", ") + "]"
}

func quoteList(node *yaml.Node) string {
	values := make([]string, 0, len(node.Content))
	for _, item := range node.Content {
		values = append(values, inlineValue(item))
	}
	return "[" + strings.Join(values, ", ") + "]"
}

// convertSchema renders a database declaration. Tables, columns, keys, checks,
// and indexes keep the YAML key names so a reader can compare the two forms.
func convertSchema(mapping *yaml.Node) (string, []Diagnostic) {
	database := fields(mapping)["database"]
	if database == nil {
		return "", []Diagnostic{{Code: CodeConvertUnsupported, Severity: "error", Message: "database is missing"}}
	}
	top := fields(database)
	var out strings.Builder
	out.WriteString(commentFor(mapping, "database", ""))
	out.WriteString("databases {\n")
	out.WriteString("  main {\n")
	out.WriteString(commentFor(database, "profile", "    "))
	if profile, ok := scalar(top["profile"]); ok {
		fmt.Fprintf(&out, "    profile: %s\n", profile)
	}
	out.WriteString(commentFor(database, "tables", "    "))
	if tables := top["tables"]; tables != nil && tables.Kind == yaml.MappingNode {
		out.WriteString("    tables {\n")
		for _, table := range pairs(tables) {
			out.WriteString(commentLines(table.key, "      "))
			fmt.Fprintf(&out, "      %s {\n", table.name)
			body := fields(table.node)
			out.WriteString(commentFor(table.node, "columns", "        "))
			if columns := body["columns"]; columns != nil {
				out.WriteString("        columns {\n")
				for _, column := range pairs(columns) {
					out.WriteString(commentLines(column.key, "          "))
					fmt.Fprintf(&out, "          %s: %s\n", column.name, convertColumn(column.node))
				}
				out.WriteString("        }\n")
			}
			out.WriteString(commentFor(table.node, "primary_key", "        "))
			if key := body["primary_key"]; key != nil {
				fmt.Fprintf(&out, "        primary_key: %s\n", quoteList(key))
			}
			for _, group := range []string{"unique", "foreign_keys", "indexes", "checks"} {
				node := body[group]
				if node == nil {
					continue
				}
				out.WriteString(commentFor(table.node, group, "        "))
				fmt.Fprintf(&out, "        %s {\n", group)
				for _, entry := range pairs(node) {
					out.WriteString(commentLines(entry.key, "          "))
					writeTableKey(&out, entry, "          ")
				}
				out.WriteString("        }\n")
			}
			out.WriteString("      }\n")
		}
		out.WriteString("    }\n")
	}
	out.WriteString("  }\n")
	out.WriteString("}\n")
	return out.String(), nil
}

// convertColumn renders one column declaration. Keys keep their YAML spelling.
func convertColumn(node *yaml.Node) string {
	var parts []string
	for _, entry := range pairs(node) {
		switch entry.name {
		case "type":
			// A type is an identifier, not a string: `type: id`, not `type: "id"`.
			if value, ok := scalar(entry.node); ok {
				parts = append(parts, "type: "+value)
			}
		case "primary_key", "nullable", "unique":
			if value, ok := literal(entry.node); ok {
				parts = append(parts, entry.name+": "+value)
			}
		case "references":
			if auth := fields(entry.node)["auth"]; auth != nil {
				parts = append(parts, "references: { auth: user }")
			} else if value, ok := literal(entry.node); ok {
				parts = append(parts, "references: "+value)
			}
		case "default":
			kind, _ := scalar(fields(entry.node)["kind"])
			inner := "kind: " + kind
			if value, ok := literal(fields(entry.node)["literal"]); ok {
				inner += ", literal: " + value
			}
			parts = append(parts, "default: { "+inner+" }")
		}
	}
	return "{ " + strings.Join(parts, ", ") + " }"
}

// writeTableKey writes one named unique key, foreign key, index, or check as
// a nested block. A body without a list of records inside stays on one line.
// Such a list breaks so each predicate under all or any gets its own line,
// and a record that holds it breaks with it.
func writeTableKey(out *strings.Builder, entry pair, indent string) {
	if entry.node.Kind != yaml.MappingNode {
		fmt.Fprintf(out, "%s%s { %s }\n", indent, entry.name, inlineValue(entry.node))
		return
	}
	if !spansLines(entry.node) {
		fmt.Fprintf(out, "%s%s { %s }\n", indent, entry.name, inlineMapping(entry.node))
		return
	}
	fmt.Fprintf(out, "%s%s {\n", indent, entry.name)
	// A block separates its entries by line, so they take no comma.
	writeRecordEntries(out, entry.node, indent+"  ", "")
	fmt.Fprintf(out, "%s}\n", indent)
}

// spansLines reports whether a value holds a list of records at any depth.
// Only such a list is too nested to read on one line; a list of plain values,
// such as the operands of in, is not.
func spansLines(node *yaml.Node) bool {
	switch node.Kind {
	case yaml.SequenceNode:
		for _, item := range node.Content {
			if item.Kind == yaml.MappingNode || spansLines(item) {
				return true
			}
		}
	case yaml.MappingNode:
		for _, entry := range pairs(node) {
			if spansLines(entry.node) {
				return true
			}
		}
	}
	return false
}

// writeRecordEntries writes the entries of a block or of a record that spans
// lines, each on its own line. A record passes the trailing comma it keeps.
func writeRecordEntries(out *strings.Builder, node *yaml.Node, indent, comma string) {
	for _, entry := range pairs(node) {
		value := nestedValue(entry.node, indent)
		if value == "" {
			continue
		}
		out.WriteString(commentLines(entry.key, indent))
		fmt.Fprintf(out, "%s%s: %s%s\n", indent, entry.name, value, comma)
	}
}

// nestedValue renders a value inside a record that spans lines. A value that
// does not hold a list of records stays on one line. A list of records breaks,
// and so does a record that holds one.
func nestedValue(node *yaml.Node, indent string) string {
	if !spansLines(node) {
		return inlineValue(node)
	}
	var out strings.Builder
	if node.Kind == yaml.SequenceNode {
		out.WriteString("[\n")
		for _, item := range node.Content {
			out.WriteString(commentLines(item, indent+"  "))
			fmt.Fprintf(&out, "%s  %s,%s\n", indent, nestedValue(item, indent+"  "), trailingComment(item))
		}
		out.WriteString(indent + "]")
		return out.String()
	}
	out.WriteString("{\n")
	writeRecordEntries(&out, node, indent+"  ", ",")
	out.WriteString(indent + "}")
	return out.String()
}

// inlineMapping renders a mapping on one line, which is the form the corpus
// uses for a key, index, or check body.
func inlineMapping(node *yaml.Node) string {
	var parts []string
	for _, entry := range pairs(node) {
		if value := inlineValue(entry.node); value != "" {
			parts = append(parts, entry.name+": "+value)
		}
	}
	return strings.Join(parts, ", ")
}

// inlineValue renders one YAML node as a .chik value: a scalar as its literal,
// a sequence as a list, and a mapping as a record. A null renders as nothing,
// which is how the language writes a value that is absent.
func inlineValue(node *yaml.Node) string {
	switch node.Kind {
	case yaml.SequenceNode:
		return quoteList(node)
	case yaml.MappingNode:
		return "{ " + inlineMapping(node) + " }"
	}
	value, _ := literal(node)
	return value
}

// convertAuth renders the authentication policy. The nested policy objects are
// written as inline records because the corpus keeps them on one line.
func convertAuth(mapping *yaml.Node) (string, []Diagnostic) {
	auth := fields(mapping)["auth"]
	if auth == nil {
		return "", []Diagnostic{{Code: CodeConvertUnsupported, Severity: "error", Message: "auth is missing"}}
	}
	var out strings.Builder
	out.WriteString(commentFor(mapping, "auth", ""))
	out.WriteString("auth {\n")
	for _, entry := range pairs(auth) {
		out.WriteString(commentLines(entry.key, "  "))
		switch entry.name {
		case "methods":
			fmt.Fprintf(&out, "  %s: %s\n", entry.name, bareList(entry.node))
		case "account_linking", "signup":
			if value, ok := scalar(entry.node); ok {
				fmt.Fprintf(&out, "  %s: %s\n", entry.name, value)
			}
		case "email":
			out.WriteString("  email: {\n")
			for _, inner := range pairs(entry.node) {
				out.WriteString(commentLines(inner.key, "    "))
				if (inner.name == "verification" || inner.name == "transport") && inner.node.Kind == yaml.ScalarNode {
					if value, ok := scalar(inner.node); ok {
						fmt.Fprintf(&out, "    %s: %s,\n", inner.name, value)
						continue
					}
				}
				fmt.Fprintf(&out, "    %s,\n", inlinePair(inner))
			}
			out.WriteString("  }\n")
		case "rate_limits":
			out.WriteString("  rate_limits: {\n")
			for _, inner := range pairs(entry.node) {
				out.WriteString(commentLines(inner.key, "    "))
				if inner.name == "signup" {
					if inner.node.Kind == yaml.MappingNode {
						var parts []string
						for _, field := range pairs(inner.node) {
							if field.name == "signal" {
								if value, ok := scalar(field.node); ok {
									parts = append(parts, "signal: "+value)
									continue
								}
							}
							if value := inlineValue(field.node); value != "" {
								parts = append(parts, field.name+": "+value)
							}
						}
						fmt.Fprintf(&out, "    signup: { %s },\n", strings.Join(parts, ", "))
						continue
					}
					if value, ok := scalar(inner.node); ok {
						fmt.Fprintf(&out, "    signup: %s,\n", value)
						continue
					}
				}
				fmt.Fprintf(&out, "    %s,\n", inlinePair(inner))
			}
			out.WriteString("  }\n")
		default:
			switch entry.node.Kind {
			case yaml.SequenceNode:
				fmt.Fprintf(&out, "  %s: %s\n", entry.name, quoteList(entry.node))
			case yaml.MappingNode:
				out.WriteString("  " + entry.name + ": {\n")
				for _, inner := range pairs(entry.node) {
					out.WriteString(commentLines(inner.key, "    "))
					fmt.Fprintf(&out, "    %s,\n", inlinePair(inner))
				}
				out.WriteString("  }\n")
			default:
				if value, ok := literal(entry.node); ok {
					fmt.Fprintf(&out, "  %s: %s\n", entry.name, value)
				}
			}
		}
	}
	out.WriteString("}\n")
	return out.String(), nil
}

func inlinePair(entry pair) string {
	switch {
	case entry.node.Kind == yaml.MappingNode:
		return entry.name + ": { " + inlineMapping(entry.node) + " }"
	case entry.node.Kind == yaml.SequenceNode:
		return entry.name + ": " + quoteList(entry.node)
	}
	if value, ok := literal(entry.node); ok {
		return entry.name + ": " + value
	}
	return entry.name
}

// convertClients renders named client apps.
func convertClients(mapping *yaml.Node) (string, []Diagnostic) {
	clients := fields(mapping)["clients"]
	if clients == nil {
		return "", []Diagnostic{{Code: CodeConvertUnsupported, Severity: "error", Message: "clients is missing"}}
	}
	var out strings.Builder
	out.WriteString(commentFor(mapping, "clients", ""))
	out.WriteString("clients {\n")
	for _, entry := range pairs(clients) {
		out.WriteString(commentLines(entry.key, "  "))
		var parts []string
		for _, field := range pairs(entry.node) {
			if (field.name == "template" || field.name == "api") && field.node.Kind == yaml.ScalarNode {
				if value, ok := scalar(field.node); ok {
					parts = append(parts, field.name+": "+value)
					continue
				}
			}
			if value := inlineValue(field.node); value != "" {
				parts = append(parts, field.name+": "+value)
			}
		}
		fmt.Fprintf(&out, "  %s: { %s }\n", entry.name, strings.Join(parts, ", "))
	}
	out.WriteString("}\n")
	return out.String(), nil
}

// convertExtensions renders the extension list as a named map, which is the
// form the role example proposes.
// ConvertExtensions moves an extensions.yml selection into the capabilities key
// of project.chik. It returns a fragment to merge into the project declaration.
func ConvertExtensions(data []byte) (string, []Diagnostic) {
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil {
		return "", []Diagnostic{{Code: CodeConvertUnsupported, Severity: "error", Message: err.Error()}}
	}
	if len(root.Content) != 1 || root.Content[0].Kind != yaml.MappingNode {
		return "", []Diagnostic{{Code: CodeConvertUnsupported, Severity: "error", Message: "the document is not a mapping"}}
	}
	return convertExtensions(root.Content[0])
}

func convertExtensions(mapping *yaml.Node) (string, []Diagnostic) {
	extensions := fields(mapping)["extensions"]
	if extensions == nil || extensions.Kind != yaml.SequenceNode {
		return "", []Diagnostic{{Code: CodeConvertUnsupported, Severity: "error", Message: "extensions is missing"}}
	}
	var entries []string
	for index, item := range extensions.Content {
		id, ok := scalar(fields(item)["id"])
		if !ok || !IsEnumValue("project.capabilities", id) {
			return "", []Diagnostic{{
				Code: CodeConvertUnsupported, Severity: "error",
				Path:    fmt.Sprintf("extensions[%d].id", index),
				Message: fmt.Sprintf("unknown capability %q", id),
			}}
		}
		entries = append(entries, fmt.Sprintf("%s: %s", capabilityName(id), id))
	}
	return "  capabilities: { " + strings.Join(entries, ", ") + " }\n", nil
}

// capabilityName is the author-facing key for a capability identifier.
func capabilityName(id string) string {
	switch id {
	case "control-plane":
		return "control_plane"
	}
	return strings.NewReplacer("/", "_", "-", "_").Replace(id)
}

func convertAPI(mapping *yaml.Node) (string, []Diagnostic) {
	services := fields(mapping)["services"]
	if services == nil || services.Kind != yaml.MappingNode {
		return "", []Diagnostic{{Code: CodeConvertUnsupported, Severity: "error", Message: "services is missing"}}
	}
	var out strings.Builder
	out.WriteString(commentFor(mapping, "services", ""))
	out.WriteString("services {\n")
	for _, serviceName := range slices.Sorted(maps.Keys(fields(services))) {
		service := fields(services)[serviceName]
		out.WriteString(commentFor(services, serviceName, "  "))
		fmt.Fprintf(&out, "  %s {\n", serviceName)
		out.WriteString(commentFor(service, "operations", "    "))
		out.WriteString("    operations {\n")
		operations := fields(fields(service)["operations"])
		for _, operationName := range slices.Sorted(maps.Keys(operations)) {
			operation := operations[operationName]
			opFields := fields(operation)
			out.WriteString(commentFor(fields(service)["operations"], operationName, "      "))
			prefix := ""
			if flag := opFields["internal"]; flag != nil {
				if strings.EqualFold(flag.Value, "true") {
					prefix = "internal "
				}
				out.WriteString(commentFor(operation, "internal", "      "))
			}
			if flag := opFields["public"]; flag != nil {
				if strings.EqualFold(flag.Value, "true") {
					prefix = "public "
				}
				out.WriteString(commentFor(operation, "public", "      "))
			}
			fmt.Fprintf(&out, "      %s%s%s%s -> %s%s\n", prefix, operationName,
				convertParams(opFields["input"]), convertGroups(opFields["one_of"]),
				convertResult(opFields["output"]), trailingComment(operation))
		}
		out.WriteString("    }\n  }\n")
	}
	out.WriteString("}\n")
	return out.String(), nil
}

func convertStreams(mapping *yaml.Node) (string, []Diagnostic) {
	seenTop := map[string]bool{}
	for _, entry := range pairs(mapping) {
		if entry.name != "streams" {
			return "", []Diagnostic{{Code: CodeConvertUnsupported, Severity: "error", Path: entry.name, Message: fmt.Sprintf("unknown top-level key %q in streams file", entry.name)}}
		}
		if seenTop[entry.name] {
			return "", []Diagnostic{{Code: CodeConvertUnsupported, Severity: "error", Path: entry.name, Message: "streams is declared twice"}}
		}
		seenTop[entry.name] = true
	}
	streams := fields(mapping)["streams"]
	if streams == nil || streams.Kind != yaml.MappingNode {
		return "", []Diagnostic{{Code: CodeConvertUnsupported, Severity: "error", Message: "streams is missing"}}
	}
	var out strings.Builder
	out.WriteString(commentFor(mapping, "streams", ""))
	out.WriteString("streams {\n")
	seenStreams := map[string]bool{}
	for _, streamEntry := range pairs(streams) {
		if seenStreams[streamEntry.name] {
			return "", []Diagnostic{{Code: CodeConvertUnsupported, Severity: "error", Path: "streams." + streamEntry.name, Message: "stream is declared twice"}}
		}
		seenStreams[streamEntry.name] = true
		if streamEntry.node == nil || streamEntry.node.Kind != yaml.MappingNode {
			return "", []Diagnostic{{Code: CodeConvertUnsupported, Severity: "error", Path: "streams." + streamEntry.name, Message: "stream must be a mapping"}}
		}
		out.WriteString(commentLines(streamEntry.key, "  "))
		fmt.Fprintf(&out, "  %s {\n", streamEntry.name)
		seenKeys := map[string]bool{}
		for _, entry := range pairs(streamEntry.node) {
			if seenKeys[entry.name] {
				return "", []Diagnostic{{Code: CodeConvertUnsupported, Severity: "error", Path: "streams." + streamEntry.name + "." + entry.name, Message: entry.name + " is declared twice"}}
			}
			seenKeys[entry.name] = true
			out.WriteString(commentLines(entry.key, "    "))
			switch entry.name {
			case "table":
				value, ok := scalar(entry.node)
				if !ok || entry.node.Tag != "!!str" {
					return "", []Diagnostic{{Code: CodeConvertUnsupported, Severity: "error", Path: "streams." + streamEntry.name + ".table", Message: "table must be a string"}}
				}
				fmt.Fprintf(&out, "    table: %q\n", value)
			case "partition_by":
				if entry.node == nil || entry.node.Kind != yaml.SequenceNode || len(entry.node.Content) == 0 {
					return "", []Diagnostic{{Code: CodeConvertUnsupported, Severity: "error", Path: "streams." + streamEntry.name + ".partition_by", Message: "partition_by must be a non-empty list of strings"}}
				}
				for _, item := range entry.node.Content {
					if item == nil || item.Kind != yaml.ScalarNode || item.Tag != "!!str" {
						return "", []Diagnostic{{Code: CodeConvertUnsupported, Severity: "error", Path: "streams." + streamEntry.name + ".partition_by", Message: "partition_by entries must be strings"}}
					}
				}
				fmt.Fprintf(&out, "    partition_by: %s\n", quoteList(entry.node))
			case "retention_days":
				value, ok := literal(entry.node)
				if !ok || entry.node.Tag != "!!int" {
					return "", []Diagnostic{{Code: CodeConvertUnsupported, Severity: "error", Path: "streams." + streamEntry.name + ".retention_days", Message: "retention_days must be an integer"}}
				}
				fmt.Fprintf(&out, "    retention_days: %s\n", value)
			case "fields":
				if entry.node == nil || entry.node.Kind != yaml.MappingNode || len(entry.node.Content) == 0 {
					return "", []Diagnostic{{Code: CodeConvertUnsupported, Severity: "error", Path: "streams." + streamEntry.name + ".fields", Message: "fields must be a non-empty mapping"}}
				}
				out.WriteString("    fields: {\n")
				for _, field := range pairs(entry.node) {
					out.WriteString(commentLines(field.key, "      "))
					fmt.Fprintf(&out, "      %s: %s,\n", field.name, convertFieldType(field.node)+optionalSuffix(field.node))
				}
				out.WriteString("    }\n")
			default:
				return "", []Diagnostic{{Code: CodeConvertUnsupported, Severity: "error", Path: "streams." + streamEntry.name + "." + entry.name, Message: fmt.Sprintf("unknown stream key %q", entry.name)}}
			}
		}
		out.WriteString("  }\n")
	}
	out.WriteString("}\n")
	return out.String(), nil
}

func convertAnalytics(mapping *yaml.Node) (string, []Diagnostic) {
	seenTop := map[string]bool{}
	var collectionNode, eventsNode *yaml.Node
	for _, entry := range pairs(mapping) {
		if seenTop[entry.name] {
			return "", []Diagnostic{{Code: CodeConvertUnsupported, Severity: "error", Path: entry.name, Message: fmt.Sprintf("duplicate top-level key %q", entry.name)}}
		}
		seenTop[entry.name] = true
		switch entry.name {
		case "collection":
			collectionNode = entry.node
		case "events":
			eventsNode = entry.node
		default:
			return "", []Diagnostic{{Code: CodeConvertUnsupported, Severity: "error", Path: entry.name, Message: fmt.Sprintf("unknown analytics key %q", entry.name)}}
		}
	}
	if collectionNode == nil && eventsNode == nil {
		return "", []Diagnostic{{Code: CodeConvertUnsupported, Severity: "error", Message: "analytics events or collection is required"}}
	}
	var out strings.Builder
	out.WriteString("analytics {\n")
	if collectionNode != nil {
		if collectionNode.Kind != yaml.MappingNode {
			return "", []Diagnostic{{Code: CodeConvertUnsupported, Severity: "error", Path: "collection", Message: "collection must be a mapping"}}
		}
		out.WriteString(commentFor(mapping, "collection", "  "))
		out.WriteString("  collection {\n")
		seenCollection := map[string]bool{}
		for _, entry := range pairs(collectionNode) {
			if seenCollection[entry.name] {
				return "", []Diagnostic{{Code: CodeConvertUnsupported, Severity: "error", Path: "collection." + entry.name, Message: fmt.Sprintf("duplicate collection key %q", entry.name)}}
			}
			seenCollection[entry.name] = true
			out.WriteString(commentLines(entry.key, "    "))
			switch entry.name {
			case "events":
				if entry.node == nil || entry.node.Kind != yaml.ScalarNode || entry.node.Tag != "!!bool" {
					return "", []Diagnostic{{Code: CodeConvertUnsupported, Severity: "error", Path: "collection.events", Message: "collection.events must be a boolean"}}
				}
				var b bool
				if err := entry.node.Decode(&b); err != nil {
					return "", []Diagnostic{{Code: CodeConvertUnsupported, Severity: "error", Path: "collection.events", Message: "collection.events must be a boolean"}}
				}
				fmt.Fprintf(&out, "    events: %t\n", b)
			case "consent":
				value, ok := scalar(entry.node)
				if !ok || entry.node.Tag != "!!str" || !IsEnumValue("analytics.collection.consent", value) {
					return "", []Diagnostic{{Code: CodeConvertUnsupported, Severity: "error", Path: "collection.consent", Message: "collection.consent must be required or granted"}}
				}
				fmt.Fprintf(&out, "    consent: %s\n", value)
			default:
				return "", []Diagnostic{{Code: CodeConvertUnsupported, Severity: "error", Path: "collection." + entry.name, Message: fmt.Sprintf("unknown collection key %q", entry.name)}}
			}
		}
		out.WriteString("  }\n")
	}
	if eventsNode != nil {
		if eventsNode.Kind != yaml.MappingNode {
			return "", []Diagnostic{{Code: CodeConvertUnsupported, Severity: "error", Path: "events", Message: "events must be a mapping"}}
		}
		out.WriteString(commentFor(mapping, "events", "  "))
		out.WriteString("  events {\n")
		seenEvents := map[string]bool{}
		for _, eventEntry := range pairs(eventsNode) {
			if seenEvents[eventEntry.name] {
				return "", []Diagnostic{{Code: CodeConvertUnsupported, Severity: "error", Path: "events." + eventEntry.name, Message: fmt.Sprintf("duplicate event %q", eventEntry.name)}}
			}
			seenEvents[eventEntry.name] = true
			if eventEntry.node == nil || eventEntry.node.Kind != yaml.MappingNode {
				return "", []Diagnostic{{Code: CodeConvertUnsupported, Severity: "error", Path: "events." + eventEntry.name, Message: "event must be a mapping"}}
			}
			out.WriteString(commentLines(eventEntry.key, "    "))
			fmt.Fprintf(&out, "    %s {\n", eventEntry.name)
			seenKeys := map[string]bool{}
			for _, entry := range pairs(eventEntry.node) {
				if seenKeys[entry.name] {
					return "", []Diagnostic{{Code: CodeConvertUnsupported, Severity: "error", Path: "events." + eventEntry.name + "." + entry.name, Message: fmt.Sprintf("duplicate event key %q", entry.name)}}
				}
				seenKeys[entry.name] = true
				out.WriteString(commentLines(entry.key, "      "))
				switch entry.name {
				case "from":
					items, ok := yamlStringList(entry.node)
					if !ok || len(items) == 0 {
						return "", []Diagnostic{{Code: CodeConvertUnsupported, Severity: "error", Path: "events." + eventEntry.name + ".from", Message: "from must be a non-empty list of strings"}}
					}
					fmt.Fprintf(&out, "      from: %s\n", formatQuotedStrings(items))
				case "fields":
					if entry.node == nil || entry.node.Kind != yaml.MappingNode || len(entry.node.Content) == 0 {
						return "", []Diagnostic{{Code: CodeConvertUnsupported, Severity: "error", Path: "events." + eventEntry.name + ".fields", Message: "fields must be a non-empty mapping"}}
					}
					out.WriteString("      fields: {\n")
					for _, field := range pairs(entry.node) {
						out.WriteString(commentLines(field.key, "        "))
						fmt.Fprintf(&out, "        %s: %s,\n", field.name, convertFieldType(field.node)+optionalSuffix(field.node)+defaultSuffix(field.node))
					}
					out.WriteString("      }\n")
				default:
					return "", []Diagnostic{{Code: CodeConvertUnsupported, Severity: "error", Path: "events." + eventEntry.name + "." + entry.name, Message: fmt.Sprintf("unknown event key %q", entry.name)}}
				}
			}
			out.WriteString("    }\n")
		}
		out.WriteString("  }\n")
	}
	out.WriteString("}\n")
	return out.String(), nil
}

func convertSurveys(mapping *yaml.Node) (string, []Diagnostic) {
	seenTop := map[string]bool{}
	var surveysNode *yaml.Node
	for _, entry := range pairs(mapping) {
		if seenTop[entry.name] {
			return "", []Diagnostic{{Code: CodeConvertUnsupported, Severity: "error", Path: entry.name, Message: fmt.Sprintf("duplicate top-level key %q", entry.name)}}
		}
		seenTop[entry.name] = true
		if entry.name != "surveys" {
			return "", []Diagnostic{{Code: CodeConvertUnsupported, Severity: "error", Path: entry.name, Message: fmt.Sprintf("unknown surveys key %q", entry.name)}}
		}
		surveysNode = entry.node
	}
	if surveysNode == nil || surveysNode.Kind != yaml.MappingNode {
		return "", []Diagnostic{{Code: CodeConvertUnsupported, Severity: "error", Message: "surveys is missing"}}
	}
	var out strings.Builder
	out.WriteString(commentFor(mapping, "surveys", ""))
	out.WriteString("surveys {\n")
	seenSurveys := map[string]bool{}
	for _, surveyEntry := range pairs(surveysNode) {
		path := "surveys." + surveyEntry.name
		if seenSurveys[surveyEntry.name] {
			return "", []Diagnostic{{Code: CodeConvertUnsupported, Severity: "error", Path: path, Message: fmt.Sprintf("duplicate survey %q", surveyEntry.name)}}
		}
		seenSurveys[surveyEntry.name] = true
		if surveyEntry.node == nil || surveyEntry.node.Kind != yaml.MappingNode {
			return "", []Diagnostic{{Code: CodeConvertUnsupported, Severity: "error", Path: path, Message: "survey must be a mapping"}}
		}
		out.WriteString(commentLines(surveyEntry.key, "  "))
		fmt.Fprintf(&out, "  %s {\n", surveyEntry.name)
		if diags := convertSurveySettings(&out, surveyEntry.node, path, "    ", true); diags != nil {
			return "", diags
		}
		out.WriteString("  }\n")
	}
	out.WriteString("}\n")
	return out.String(), nil
}

// convertSurveySettings writes the settings of one survey or one question. It
// checks only that each value has a .chik spelling; the declaration rules are
// applied when the converted file is parsed again.
func convertSurveySettings(out *strings.Builder, node *yaml.Node, path, indent string, survey bool) []Diagnostic {
	refuse := func(name, message string) []Diagnostic {
		return []Diagnostic{{Code: CodeConvertUnsupported, Severity: "error", Path: path + "." + name, Message: message}}
	}
	seen := map[string]bool{}
	for _, entry := range pairs(node) {
		if seen[entry.name] {
			return refuse(entry.name, fmt.Sprintf("duplicate survey key %q", entry.name))
		}
		seen[entry.name] = true
		out.WriteString(commentLines(entry.key, indent))
		if survey && entry.name == "questions" {
			if entry.node == nil || entry.node.Kind != yaml.MappingNode {
				return refuse(entry.name, "questions must be a mapping")
			}
			out.WriteString(indent + "questions {\n")
			for _, question := range pairs(entry.node) {
				if question.node == nil || question.node.Kind != yaml.MappingNode {
					return refuse("questions."+question.name, "question must be a mapping")
				}
				out.WriteString(commentLines(question.key, indent+"  "))
				fmt.Fprintf(out, "%s  %s {\n", indent, question.name)
				if diags := convertSurveySettings(out, question.node, path+".questions."+question.name, indent+"    ", false); diags != nil {
					return diags
				}
				out.WriteString(indent + "  }\n")
			}
			out.WriteString(indent + "}\n")
			continue
		}
		known := map[string]bool{"type": !survey, "question": !survey, "required": !survey, "labels": !survey, "choices": !survey, "locales": survey, "show_after": survey, "share": survey, "once": survey, "stop_after": survey, "text": survey}
		if !known[entry.name] {
			return refuse(entry.name, fmt.Sprintf("unknown survey key %q", entry.name))
		}
		// The form texts put one text on each line.
		if survey && entry.name == "text" && entry.node != nil && entry.node.Kind == yaml.MappingNode {
			fmt.Fprintf(out, "%stext: {\n", indent)
			for _, field := range pairs(entry.node) {
				value, ok := surveyLiteral(field.node)
				if !ok || !surveyKey.MatchString(field.name) {
					return refuse(entry.name, "text holds a value with no .chik spelling")
				}
				out.WriteString(commentLines(field.key, indent+"  "))
				fmt.Fprintf(out, "%s  %s: %s,\n", indent, field.name, value)
			}
			out.WriteString(indent + "}\n")
			continue
		}
		// choices and labels put one item on each line, the rest stay inline.
		if (entry.name == "choices" || entry.name == "labels") && entry.node != nil && entry.node.Kind == yaml.SequenceNode {
			fmt.Fprintf(out, "%s%s: [\n", indent, entry.name)
			for _, item := range entry.node.Content {
				value, ok := surveyLiteral(item)
				if !ok {
					return refuse(entry.name, entry.name+" holds a value with no .chik spelling")
				}
				out.WriteString(commentLines(item, indent+"  "))
				fmt.Fprintf(out, "%s  %s,\n", indent, value)
			}
			out.WriteString(indent + "]\n")
			continue
		}
		if !survey && entry.name == "type" {
			if text, ok := scalar(entry.node); ok && entry.node.Tag == "!!str" {
				fmt.Fprintf(out, "%stype: %s\n", indent, text)
				continue
			}
		}
		value, ok := surveyLiteral(entry.node)
		if !ok {
			return refuse(entry.name, entry.name+" holds a value with no .chik spelling")
		}
		fmt.Fprintf(out, "%s%s: %s\n", indent, entry.name, value)
	}
	return nil
}

// surveyLiteral writes a survey value. A string stays a string: the words true,
// false, and numbers are different declarations.
func surveyLiteral(node *yaml.Node) (string, bool) {
	if node == nil {
		return "", false
	}
	switch node.Kind {
	case yaml.ScalarNode:
		switch node.Tag {
		case "!!str":
			return literalValue(node)
		case "!!bool":
			value, ok := yamlBool(node)
			return strconv.FormatBool(value), ok
		case "!!int":
			return literal(node)
		}
	case yaml.SequenceNode:
		items := make([]string, 0, len(node.Content))
		for _, item := range node.Content {
			value, ok := surveyLiteral(item)
			if !ok {
				return "", false
			}
			items = append(items, value)
		}
		return "[" + strings.Join(items, ", ") + "]", true
	case yaml.MappingNode:
		fields := make([]string, 0, len(node.Content)/2)
		for _, field := range pairs(node) {
			value, ok := surveyLiteral(field.node)
			if !ok || !surveyKey.MatchString(field.name) {
				return "", false
			}
			fields = append(fields, field.name+": "+value)
		}
		return "{" + strings.Join(fields, ", ") + "}", true
	}
	return "", false
}

// surveyKey is a record key the lexer reads as one name.
var surveyKey = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// yamlStringList extracts a sequence of string scalars from a YAML node.
func yamlStringList(node *yaml.Node) ([]string, bool) {
	if node == nil || node.Kind != yaml.SequenceNode {
		return nil, false
	}
	items := make([]string, 0, len(node.Content))
	for _, item := range node.Content {
		if item == nil || item.Kind != yaml.ScalarNode || item.Tag != "!!str" {
			return nil, false
		}
		items = append(items, item.Value)
	}
	return items, true
}

func validateConvertedRole(role, text string, diags []Diagnostic) (string, []Diagnostic) {
	if len(diags) != 0 {
		return "", diags
	}
	file := Parse("chik/"+role+".chik", text)
	if len(file.Diagnostics) != 0 {
		refusals := make([]Diagnostic, 0, len(file.Diagnostics))
		for _, d := range file.Diagnostics {
			refusals = append(refusals, Diagnostic{
				Code:     CodeConvertUnsupported,
				Severity: "error",
				Path:     d.Path,
				Message:  d.Message,
			})
		}
		return "", refusals
	}
	return text, nil
}

// yamlBool decodes a YAML 1.2 boolean scalar (true/True/TRUE/false/False/FALSE).
func yamlBool(node *yaml.Node) (bool, bool) {
	if node == nil || node.Kind != yaml.ScalarNode || node.Tag != "!!bool" {
		return false, false
	}
	var value bool
	if err := node.Decode(&value); err != nil {
		return false, false
	}
	return value, true
}

// formatQuotedStrings formats string items as a .chik list literal.
func formatQuotedStrings(items []string) string {
	quoted := make([]string, 0, len(items))
	for _, item := range items {
		quoted = append(quoted, fmt.Sprintf("%q", item))
	}
	return "[" + strings.Join(quoted, ", ") + "]"
}

// convertGroups renders an operation's one_of clause. Groups are sorted by
// name, as services and operations are, so the file does not depend on the
// YAML key order.
func convertGroups(node *yaml.Node) string {
	if node == nil {
		return ""
	}
	groups := fields(node)
	clauses := make([]string, 0, len(groups))
	for _, group := range slices.Sorted(maps.Keys(groups)) {
		var members []string
		for _, member := range groups[group].Content {
			members = append(members, member.Value)
		}
		clauses = append(clauses, group+": ["+strings.Join(members, ", ")+"]")
	}
	return " one_of(" + strings.Join(clauses, ", ") + ")"
}

// commentFor renders the comment written above a named entry. YAML attaches it
// to the key, not to the value, so the mapping is searched by name.
func commentFor(mapping *yaml.Node, name, indent string) string {
	for _, entry := range pairs(mapping) {
		if entry.name == name {
			return commentLines(entry.key, indent)
		}
	}
	return ""
}

// serviceNode returns the mapping a service name points at, which is where
// YAML attaches the comment written above the service.
func serviceNode(services map[string]*yaml.Node, name string) *yaml.Node {
	return services[name]
}

// operationKey returns the mapping an operation name points at.
func operationKey(operations map[string]*yaml.Node, name string) *yaml.Node {
	return operations[name]
}

func convertParams(input *yaml.Node) string {
	if input == nil {
		return "()"
	}
	var parts []string
	for _, entry := range pairs(input) {
		parts = append(parts, entry.name+": "+convertFieldType(entry.node)+optionalSuffix(entry.node)+defaultSuffix(entry.node))
	}
	return "(" + strings.Join(parts, ", ") + ")"
}

// convertResult lays out an operation result. A result whose fields are all
// scalars stays on the operation line; one that contains a record breaks onto
// its own lines. The corpus decides this, so the rule is not a preference.
func convertResult(output *yaml.Node) string {
	if output == nil {
		return "{}"
	}
	entries := pairs(output)
	if len(entries) == 0 {
		return "{}"
	}
	nested := false
	for _, entry := range entries {
		if fieldHasRecord(entry.node) {
			nested = true
		}
	}
	if !nested {
		var parts []string
		for _, entry := range entries {
			parts = append(parts, entry.name+": "+convertFieldType(entry.node))
		}
		return "{ " + strings.Join(parts, ", ") + " }"
	}
	var out strings.Builder
	out.WriteString("{\n")
	for _, entry := range entries {
		fmt.Fprintf(&out, "        %s: %s,\n", entry.name, convertFieldType(entry.node))
	}
	out.WriteString("      }")
	return out.String()
}

// fieldHasRecord reports whether a field type contains a record, directly or as
// a list element.
func fieldHasRecord(node *yaml.Node) bool {
	meta := fields(node)
	kind, _ := scalar(meta["type"])
	return kind == "object" || kind == "list" && len(fields(meta["items"])) > 0
}

// convertFieldType reads one API field: its type, and the nullable and
// optional modifiers. A one_of group on a list field's items has no form, so
// the field is left for checkConvertible to refuse rather than dropping it.
func convertFieldType(node *yaml.Node) string {
	meta := fields(node)
	if meta["one_of"] != nil {
		return ""
	}
	kind, _ := scalar(meta["type"])
	result := kind
	switch kind {
	case "list", "object":
		key := "fields"
		if kind == "list" {
			key = "items"
		}
		entries := pairs(meta[key])
		if kind == "list" && len(entries) == 0 {
			return "string[]"
		}
		parts := make([]string, 0, len(entries))
		for _, entry := range entries {
			parts = append(parts, entry.name+": "+convertFieldType(entry.node)+optionalSuffix(entry.node)+defaultSuffix(entry.node))
		}
		result = "{ " + strings.Join(parts, ", ") + " }"
		if kind == "list" {
			result += "[]"
		}
	case "":
		return "string"
	}
	if nullable, ok := yamlBool(meta["nullable"]); ok && nullable {
		result += "?"
	}
	return result
}

// defaultSuffix renders an input default after the field's modifiers:
// `string optional = ""`. checkConvertible refuses a default the grammar
// cannot write, so a default that reaches here renders or the field does not.
func defaultSuffix(node *yaml.Node) string {
	literal, ok := literalValue(fields(node)["default"])
	if !ok {
		return ""
	}
	return " = " + literal
}

// literalValue renders a YAML scalar, sequence, or mapping as a .chik
// literal. A string is quoted, null stays null, and a list or a record keeps
// its shape.
func literalValue(node *yaml.Node) (string, bool) {
	if node == nil {
		return "", false
	}
	switch node.Kind {
	case yaml.ScalarNode:
		if node.Tag == "!!null" {
			return "null", true
		}
		// JSON escapes are the ones the .chik lexer reads.
		value, err := json.Marshal(node.Value)
		return string(value), err == nil
	case yaml.SequenceNode:
		var items []string
		for _, item := range node.Content {
			value, ok := literalValue(item)
			if !ok {
				return "", false
			}
			items = append(items, value)
		}
		return "[" + strings.Join(items, ", ") + "]", true
	case yaml.MappingNode:
		var entries []string
		for _, entry := range pairs(node) {
			value, ok := literalValue(entry.node)
			if !ok {
				return "", false
			}
			entries = append(entries, entry.name+": "+value)
		}
		return "{" + strings.Join(entries, ", ") + "}", true
	}
	return "", false
}

// optionalSuffix renders the optional marker. A field that may be omitted is
// written `name: type optional`; a nullable value is `type?`. Keeping them
// apart matters because a nullable field is still required.
func optionalSuffix(node *yaml.Node) string {
	if optional, ok := yamlBool(fields(node)["optional"]); ok && optional {
		return " optional"
	}
	return ""
}
