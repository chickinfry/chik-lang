package chiklang

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"
	"golang.org/x/text/encoding/unicode"
	"golang.org/x/text/transform"
)

// refusal reports a declaration the converter cannot express without loss.
// Conversion is not allowed to drop a key: a lost default, a lost one_of
// group, or an unknown field would change the declaration silently, and the
// converted file would look complete.
type refusal struct {
	path    string
	message string
	span    Range
}

// checkConvertible walks the document and collects every construct with no
// .chik form. It runs before rendering so a refusal never leaves a partial
// result.
func checkConvertible(role string, node *yaml.Node, source []byte) []refusal {
	var context apiMapping
	switch role {
	case "api":
		context = apiDocument
	case "streams":
		context = streamsDocument
	case "analytics":
		context = analyticsDocument
	case "surveys":
		context = surveysDocument
	}
	c := convertCheck{source: source, role: role}
	if role == "project" {
		c.checkProjectKV(node)
		c.checkProjectAI(node)
		seen := map[string]bool{}
		for _, entry := range pairs(node) {
			if entry.name == "web_push" {
				if seen[entry.name] {
					c.refuseKey(entry.name, "web_push is declared twice", entry.key)
				}
				seen[entry.name] = true
				if entry.node.Tag != "!!bool" {
					c.refuseKey(entry.name, "web_push must be true or false", entry.key)
				}
			}
			if entry.name == "capabilities" {
				if seen[entry.name] {
					c.refuse(entry.name, "capabilities is declared twice")
				}
				seen[entry.name] = true
				if entry.node.Kind != yaml.MappingNode {
					c.refuse(entry.name, "capabilities must map names to reviewed identifiers")
				}
				names := map[string]bool{}
				for _, capability := range pairs(entry.node) {
					if capability.key.Tag != "!!str" || !lowerSnake.MatchString(capability.name) || names[capability.name] || capability.node.Tag != "!!str" {
						c.refuse("capabilities."+capability.name, "capabilities must map unique lower_snake_case names to strings")
					} else if !IsEnumValue("project.capabilities", capability.node.Value) {
						c.refuse("capabilities."+capability.name, fmt.Sprintf("unknown capability %q", capability.node.Value))
					}
					names[capability.name] = true
				}
			}
		}
	}
	c.walk(node, "", context)
	return c.refusals
}

type convertCheck struct {
	refusals []refusal
	source   []byte
	lines    []string
	role     string
}

type apiMapping int

const (
	otherMapping apiMapping = iota
	apiDocument
	apiServiceNames
	apiService
	apiOperationNames
	apiOperation
	apiInputNames
	apiInputField
	apiOutputNames
	apiOutputField
	streamsDocument
	streamsNames
	streamsEntry
	streamsFieldNames
	streamsField
	analyticsDocument
	analyticsEvents
	analyticsEventEntry
	analyticsFieldNames
	analyticsField
	surveysDocument
	surveysNames
	surveysEntry
)

// child identifies maps of customer names separately from their declarations.
func (context apiMapping) child(name string) apiMapping {
	switch context {
	case streamsDocument:
		if name == "streams" {
			return streamsNames
		}
	case streamsNames:
		return streamsEntry
	case streamsEntry:
		if name == "fields" {
			return streamsFieldNames
		}
	case streamsFieldNames:
		return streamsField
	case streamsField:
		if name == "fields" || name == "items" {
			return streamsFieldNames
		}
	case analyticsDocument:
		if name == "events" {
			return analyticsEvents
		}
	case analyticsEvents:
		return analyticsEventEntry
	case analyticsEventEntry:
		if name == "fields" {
			return analyticsFieldNames
		}
	case analyticsFieldNames:
		return analyticsField
	case analyticsField:
		if name == "fields" || name == "items" {
			return analyticsFieldNames
		}
	case surveysDocument:
		if name == "surveys" {
			return surveysNames
		}
	case surveysNames:
		return surveysEntry
	case apiDocument:
		if name == "services" {
			return apiServiceNames
		}
	case apiServiceNames:
		return apiService
	case apiService:
		if name == "operations" {
			return apiOperationNames
		}
	case apiOperationNames:
		return apiOperation
	case apiOperation:
		switch name {
		case "input":
			return apiInputNames
		case "output":
			return apiOutputNames
		}
	case apiInputNames:
		return apiInputField
	case apiOutputNames:
		return apiOutputField
	case apiInputField:
		if name == "fields" || name == "items" {
			return apiInputNames
		}
	case apiOutputField:
		if name == "fields" || name == "items" {
			return apiOutputNames
		}
	}
	return otherMapping
}

func (c *convertCheck) refuse(path, message string) {
	c.refusals = append(c.refusals, refusal{path: path, message: message})
}

func (c *convertCheck) refuseKey(path, message string, key *yaml.Node) {
	c.refusals = append(c.refusals, refusal{
		path:    path,
		message: message,
		span: Range{
			Start: Pos{Line: key.Line, Column: key.Column},
			End:   c.kvKeyEnd(key),
		},
	})
}

var yamlLineBreaks = strings.NewReplacer("\r\n", "\n", "\r", "\n", "\u0085", "\n", "\u2028", "\n", "\u2029", "\n")

// YAML nodes expose the start mark and decoded value. Recover the end mark for
// a KV name, whose decoded spelling contains only ASCII letters, digits and underscores.
func (c *convertCheck) kvKeyEnd(key *yaml.Node) Pos {
	start := Pos{Line: key.Line, Column: key.Column}
	if c.lines == nil {
		decoder := unicode.BOMOverride(unicode.UTF8.NewDecoder())
		source, _, err := transform.Bytes(decoder, c.source)
		if err != nil {
			return start
		}
		c.lines = strings.Split(yamlLineBreaks.Replace(string(source)), "\n")
	}

	lineNumber := start.Line
	if lineNumber < 1 || lineNumber > len(c.lines) {
		return start
	}
	offset, _ := offsetOf(c.lines[lineNumber-1], Pos{Line: 1, Column: key.Column})
	rest := c.lines[lineNumber-1][offset:]
	for strings.HasPrefix(rest, "&") || strings.HasPrefix(rest, "!") {
		if i := strings.IndexAny(rest, " \t"); i >= 0 {
			rest = strings.TrimLeft(rest[i:], " \t")
		} else {
			rest = ""
		}
		for rest == "" || strings.HasPrefix(rest, "#") {
			lineNumber++
			if lineNumber > len(c.lines) {
				return start
			}
			rest = strings.TrimLeft(c.lines[lineNumber-1], " \t")
		}
	}

	width := len(key.Value)
	switch {
	case key.Style&(yaml.SingleQuotedStyle|yaml.DoubleQuotedStyle) != 0:
		// A quote inside the token would decode to a character forbidden in a KV name.
		if rest == "" || (rest[0] != '\'' && rest[0] != '"') {
			return start
		}
		quote := rest[0]
		width = 1
		for {
			if end := strings.IndexByte(rest[width:], quote); end >= 0 {
				width += end + 1
				break
			}
			lineNumber++
			if lineNumber > len(c.lines) {
				return start
			}
			rest = c.lines[lineNumber-1]
			width = 0
		}
	case key.Style&(yaml.LiteralStyle|yaml.FoldedStyle) != 0:
		// A block spelling of a KV name has one content line, followed by any chomped breaks.
		lineNumber++
		if lineNumber == len(c.lines) {
			return Pos{Line: lineNumber, Column: 1 + utf8.RuneCountInString(c.lines[lineNumber-1])}
		}
		for lineNumber < len(c.lines) && strings.Trim(c.lines[lineNumber], " ") == "" {
			lineNumber++
		}
		return Pos{Line: min(lineNumber+1, len(c.lines)), Column: 1}
	case key.Kind == yaml.AliasNode:
		width++
	}
	if width > len(rest) {
		return start
	}
	end := len(c.lines[lineNumber-1]) - len(rest) + width
	return Pos{Line: lineNumber, Column: 1 + utf8.RuneCountInString(c.lines[lineNumber-1][:end])}
}

var authKeys = map[string]map[string]yaml.Kind{
	"": {"auth": yaml.MappingNode},
	"auth": {
		"methods": yaml.SequenceNode, "origins": yaml.SequenceNode, "account_linking": yaml.ScalarNode,
		"signup": yaml.ScalarNode, "browser_session": yaml.ScalarNode, "mfa": yaml.ScalarNode,
		"session": yaml.MappingNode, "email": yaml.MappingNode, "rate_limits": yaml.MappingNode,
		"vendor": yaml.MappingNode,
	},
	"auth.vendor": {"name": yaml.ScalarNode, "issuer": yaml.ScalarNode, "audience": yaml.ScalarNode},
}

var (
	streamYAMLFieldTypes = map[string]bool{
		"id":        true,
		"string":    true,
		"timestamp": true,
		"object":    true,
		"list":      true,
	}
	analyticsYAMLFieldTypes = map[string]bool{
		"id":        true,
		"string":    true,
		"timestamp": true,
		"json":      true,
		"object":    true,
		"list":      true,
	}
)

// walk rejects aliases in any role and unsupported settings in API declarations.
func (c *convertCheck) walk(node *yaml.Node, path string, context apiMapping) {
	if node == nil {
		return
	}
	if context == streamsField && node.Kind != yaml.MappingNode {
		c.refuse(path, "stream field must be a mapping")
		return
	}
	if context == analyticsField && node.Kind != yaml.MappingNode {
		c.refuse(path, "analytics event field must be a mapping")
		return
	}
	switch node.Kind {
	case yaml.MappingNode:
		declaration := context == apiOperation || context == apiInputField || context == apiOutputField
		if context == apiOperation {
			c.checkInternalOperation(node, path)
		}
		if declaration {
			c.checkRepeatedClauses(node, path)
		}
		if context == streamsFieldNames || context == analyticsFieldNames {
			next := streamsField
			kindLabel := "stream"
			if context == analyticsFieldNames {
				next = analyticsField
				kindLabel = "analytics event"
			}
			seen := map[string]bool{}
			for _, entry := range pairs(node) {
				child := path + "." + entry.name
				if entry.key.Tag != "!!str" || !lowerSnake.MatchString(entry.name) {
					c.refuseKey(child, fmt.Sprintf("field name %q must be a lower_snake_case identifier", entry.name), entry.key)
				}
				if seen[entry.name] {
					c.refuseKey(child, fmt.Sprintf("field %q is declared twice", entry.name), entry.key)
				}
				seen[entry.name] = true
				if entry.node == nil || entry.node.Kind != yaml.MappingNode {
					c.refuseKey(child, kindLabel+" field must be a mapping", entry.key)
					continue
				}
				c.walk(entry.node, child, next)
			}
			return
		}
		if context == streamsField {
			c.checkTypedField(node, path, "stream", streamsFieldNames, streamYAMLFieldTypes)
			return
		}
		if context == analyticsField {
			c.checkTypedField(node, path, "analytics event", analyticsFieldNames, analyticsYAMLFieldTypes)
			return
		}
		var seenAuth map[string]bool
		if c.role == "auth" && authKeys[path] != nil {
			seenAuth = map[string]bool{}
		}
		for _, entry := range pairs(node) {
			child := path + "." + entry.name
			if path == "" {
				child = entry.name
			}
			if seenAuth != nil {
				kind := authKeys[path][entry.name]
				switch {
				case kind == 0 || !distinctName(entry.key, seenAuth):
					c.refuseKey(child, fmt.Sprintf("unknown or repeated auth key %q", entry.name), entry.key)
				case child == "auth" && entry.node.Tag == "!!null":
					continue
				case entry.node.Kind != kind || entry.node.Tag == "!!null":
					c.refuseKey(child, "invalid value for "+child, entry.key)
				case path == "auth.vendor" && entry.node.Tag != "!!str":
					c.refuseKey(child, child+" must be a string", entry.key)
				case child == "auth.vendor" && len(pairs(entry.node)) == 0:
					c.refuseKey(child, "auth.vendor must declare name, issuer, or audience", entry.key)
				}
			}
			if context == streamsDocument && entry.name != "streams" {
				c.refuseKey(child, fmt.Sprintf("unknown top-level key %q in streams file", entry.name), entry.key)
				continue
			}
			if context == streamsEntry {
				switch entry.name {
				case "table", "partition_by", "retention_days", "fields":
				default:
					c.refuseKey(child, fmt.Sprintf("unknown stream key %q", entry.name), entry.key)
					continue
				}
			}
			if context == apiOperation && entry.name == "price" {
				c.refuse(child, operationPriceUnavailableMessage)
			}
			if declaration {
				c.checkKey(entry.name, child, entry.node, node, context)
			}
			c.walk(entry.node, child, context.child(entry.name))
		}
	case yaml.SequenceNode:
		for index, item := range node.Content {
			// A list of the other roles has no place to write null, so the item
			// would disappear from the converted list.
			if c.role != "api" && item.Tag == "!!null" {
				c.refuse(fmt.Sprintf("%s[%d]", path, index), "a null list item has no .chik form")
			}
			c.walk(item, fmt.Sprintf("%s[%d]", path, index), otherMapping)
		}
	case yaml.AliasNode:
		c.refuse(path, "an alias has no .chik form")
	}
}

// checkTypedField validates one YAML stream or analytics event field mapping
// strictly so conversion never drops keys, coerces wrong scalar tags, or
// invents a type.
func (c *convertCheck) checkTypedField(
	node *yaml.Node,
	path string,
	kindLabel string,
	namesContext apiMapping,
	allowedTypes map[string]bool,
) {
	seen := map[string]bool{}
	var typeName string
	var typeNode, fieldsNode, itemsNode *yaml.Node
	for _, entry := range pairs(node) {
		child := path + "." + entry.name
		if seen[entry.name] {
			c.refuseKey(child, entry.name+" is declared twice", entry.key)
			continue
		}
		seen[entry.name] = true
		switch entry.name {
		case "type":
			typeNode = entry.node
			if entry.node == nil || entry.node.Kind != yaml.ScalarNode || entry.node.Tag != "!!str" {
				c.refuseKey(child, kindLabel+" field type must be a string", entry.key)
				continue
			}
			if allowedTypes[entry.node.Value] {
				typeName = entry.node.Value
			} else {
				c.refuseKey(child, fmt.Sprintf("unsupported %s field type %q", kindLabel, entry.node.Value), entry.key)
			}
		case "optional", "nullable":
			if _, ok := yamlBool(entry.node); !ok {
				c.refuseKey(child, entry.name+" must be true or false", entry.key)
			}
		case "fields":
			fieldsNode = entry.node
		case "items":
			itemsNode = entry.node
		case "one_of":
			c.refuseKey(child, "one_of is not allowed on "+kindLabel+" fields", entry.key)
		case "default":
			c.refuseKey(child, "default is not allowed on "+kindLabel+" fields", entry.key)
		default:
			c.refuseKey(child, fmt.Sprintf("unknown %s field key %q", kindLabel, entry.name), entry.key)
		}
	}
	if typeNode == nil {
		c.refuse(path, kindLabel+" field requires type")
		return
	}
	if typeName == "" {
		return
	}
	switch typeName {
	case "object":
		if itemsNode != nil {
			c.refuse(path+".items", "items is only allowed on list fields")
		}
		if fieldsNode == nil || fieldsNode.Kind != yaml.MappingNode || len(fieldsNode.Content) == 0 {
			c.refuse(path+".fields", "object field requires a non-empty fields mapping")
		} else {
			c.walk(fieldsNode, path+".fields", namesContext)
		}
	case "list":
		if fieldsNode != nil {
			c.refuse(path+".fields", "fields is only allowed on object fields")
		}
		if itemsNode == nil || itemsNode.Kind != yaml.MappingNode || len(itemsNode.Content) == 0 {
			c.refuse(path+".items", "list field requires a non-empty items mapping")
		} else {
			c.walk(itemsNode, path+".items", namesContext)
		}
	default:
		if fieldsNode != nil {
			c.refuse(path+".fields", "fields is only allowed on object fields")
		}
		if itemsNode != nil {
			c.refuse(path+".items", "items is only allowed on list fields")
		}
	}
}

// checkRepeatedClauses refuses a clause written twice. Conversion reads one of
// the two, so the other would be dropped.
func (c *convertCheck) checkRepeatedClauses(node *yaml.Node, path string) {
	seen := map[string]bool{}
	for _, entry := range pairs(node) {
		switch entry.name {
		case "public", "one_of", "default", "optional":
			if seen[entry.name] {
				c.refuseKey(path+"."+entry.name, entry.name+" is declared twice", entry.key)
			}
			seen[entry.name] = true
		}
	}
}

func (c *convertCheck) checkInternalOperation(node *yaml.Node, path string) {
	seen := false
	for _, entry := range pairs(node) {
		if entry.name != "internal" {
			continue
		}
		if seen {
			c.refuseKey(path+".internal", "internal is declared twice", entry.key)
			return
		}
		seen = true
		if entry.node.Kind != yaml.ScalarNode || entry.node.Tag != "!!bool" {
			c.refuse(path+".internal", "internal must be a boolean")
			continue
		}
		var internal bool
		if err := entry.node.Decode(&internal); err != nil {
			c.refuse(path+".internal", "internal must be a boolean")
		} else if internal {
			operation := fields(node)
			for _, name := range []string{"public", "method", "path", "offline"} {
				if operation[name] != nil {
					c.refuse(path+"."+name, name+" cannot be used on a server-only operation")
				}
			}
		}
	}
}

func (c *convertCheck) checkProjectKV(node *yaml.Node) {
	seen := false
	for _, entry := range pairs(node) {
		if entry.name != "kv" {
			continue
		}
		if seen {
			c.refuseKey("kv", "kv is declared twice", entry.key)
			return
		}
		seen = true
		if entry.node.Kind != yaml.MappingNode {
			c.refuse("kv", "kv must map store names to kinds")
			continue
		}
		seenStores := map[string]bool{}
		for _, store := range pairs(entry.node) {
			path := "kv." + store.name
			if store.key.Kind != yaml.ScalarNode || store.key.Tag != "!!str" {
				c.refuse("kv", "kv store names must be strings")
			} else if !lowerSnake.MatchString(store.name) {
				c.refuse(path, "kv store names must use lower_snake_case")
			} else if seenStores[store.name] {
				c.refuseKey(path, fmt.Sprintf("kv store %q is declared twice", store.name), store.key)
			} else {
				seenStores[store.name] = true
			}
			if store.node.Kind != yaml.ScalarNode || store.node.Tag != "!!str" {
				c.refuse(path, "kv store kinds must be strings")
			}
		}
	}
}

func (c *convertCheck) checkProjectAI(node *yaml.Node) {
	seen := false
	for _, entry := range pairs(node) {
		if entry.name != "ai" {
			continue
		}
		if seen {
			c.refuse("ai", "ai is declared twice")
			return
		}
		seen = true
		if entry.node.Kind != yaml.MappingNode || len(entry.node.Content) == 0 {
			c.refuse("ai", "ai must contain a named connection")
			continue
		}
		names := map[string]bool{}
		for _, connection := range pairs(entry.node) {
			path := "ai." + connection.name
			if connection.key.Tag != "!!str" || !lowerSnake.MatchString(connection.name) || names[connection.name] {
				c.refuse(path, "AI connection names must be unique and use lower_snake_case")
			}
			names[connection.name] = true
			fields := fields(connection.node)
			if len(connection.node.Content) != 4 || len(fields) != 2 {
				c.refuse(path, "AI connections must declare provider and snapshot")
				continue
			}
			for _, name := range []string{"provider", "snapshot"} {
				field := fields[name]
				if field == nil || field.Tag != "!!str" || field.Value == "" {
					c.refuse(path+"."+name, "AI connection fields must be nonempty strings declared once")
				}
			}
		}
	}
}

// checkKey refuses the operation and field keys the grammar cannot express.
// owner is the mapping the key sits on, which for a field's default is where
// its optional marker lives.
func (c *convertCheck) checkKey(name, path string, value, owner *yaml.Node, context apiMapping) {
	switch name {
	case "one_of":
		// A group on an operation names its input fields. A group inside a
		// list field names the fields of each item, and that has no form yet.
		if context != apiOperation {
			c.refuse(path, "a one_of group on a list field's items has no .chik form yet; keep this declaration in YAML")
		} else if !groupMap(value) {
			c.refuse(path, "one_of must map group names to lists of input field names")
		}
	case "default":
		if context != apiInputField {
			c.refuse(path, "default is allowed only on input fields")
			break
		}
		if !staticLiteral(value) {
			c.refuse(path, "a default must be a string, null, a list, or a record of those with distinct field names")
		}
		if opt, ok := yamlBool(fields(owner)["optional"]); !ok || !opt {
			c.refuse(path, "default requires optional: true")
		}
	case "optional":
		// The compiler refuses the key whatever its value, so none is dropped.
		if context == apiOutputField {
			c.refuse(path, "optional is allowed only on input fields")
		}
	case "public":
		if context != apiOperation {
			c.refuse(path, "public is allowed only on an operation")
		} else if value.Kind != yaml.ScalarNode || value.Tag != "!!bool" {
			c.refuse(path, "public must be true or false")
		}
	case "offline", "method":
		if value.Kind != yaml.ScalarNode || value.Value != "false" {
			c.refuse(path, name+" has no .chik form yet; keep this declaration in YAML")
		}
	}
}

// groupMap reports whether a one_of value maps group names to lists of
// names. The compiler decides what the names must refer to.
func groupMap(node *yaml.Node) bool {
	if node.Kind != yaml.MappingNode || len(node.Content) == 0 {
		return false
	}
	seen := map[string]bool{}
	for _, group := range pairs(node) {
		if !distinctName(group.key, seen) || group.node.Kind != yaml.SequenceNode || len(group.node.Content) == 0 {
			return false
		}
		for _, member := range group.node.Content {
			if !isName(member) {
				return false
			}
		}
	}
	return true
}

// isName reports whether a YAML scalar can be written as a bare .chik name.
// Any other text would be read as more than one name once converted.
func isName(node *yaml.Node) bool {
	return node.Kind == yaml.ScalarNode && node.Tag == "!!str" && bareName.MatchString(node.Value)
}

// distinctName is isName for a mapping key that has not appeared before.
func distinctName(key *yaml.Node, seen map[string]bool) bool {
	if !isName(key) || seen[key.Value] {
		return false
	}
	seen[key.Value] = true
	return true
}

var bareName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// staticLiteral reports whether a default is one the grammar can write: a
// string, null, a list, or a record, with a literal inside each.
func staticLiteral(node *yaml.Node) bool {
	switch node.Kind {
	case yaml.ScalarNode:
		return node.Tag == "!!str" || node.Tag == "!!null"
	case yaml.SequenceNode:
		for _, item := range node.Content {
			if !staticLiteral(item) {
				return false
			}
		}
		return true
	case yaml.MappingNode:
		seen := map[string]bool{}
		for _, entry := range pairs(node) {
			if !distinctName(entry.key, seen) || !staticLiteral(entry.node) {
				return false
			}
		}
		return true
	}
	return false
}
