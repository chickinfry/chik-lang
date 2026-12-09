package chiklang

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

var (
	lowerSnake = regexp.MustCompile(`^[a-z][a-z0-9]*(?:_[a-z0-9]+)*$`)
	upperCamel = regexp.MustCompile(`^[A-Z][A-Za-z0-9]*$`)
)

// builtinTypes are the types a declaration may name without declaring them.
var builtinTypes = map[string]bool{"id": true, "string": true, "timestamp": true, "json": true}

// Check validates names, references, cycles, and modifiers that depend on
// where a named type is used.
func Check(file *File) []Diagnostic {
	c := &checker{file: file, declared: map[string]bool{}, position: map[string]Token{}}
	c.collect()
	c.names()
	c.types()
	c.capabilities()
	c.diags = append(c.diags, checkStreams(c.file, declaredTypes(c.file), false)...)
	return c.diags
}

// capabilities rejects a repeated key in the capabilities map. The key is the
// capability's name, so a repeat would silently pick one of two identifiers.
func (c *checker) capabilities() {
	for _, block := range c.file.Root.Children {
		if block.Kind != NodeProjectBlock {
			continue
		}
		for _, entry := range block.Children {
			if entry.Name != "capabilities" {
				continue
			}
			seen := map[string]bool{}
			for _, name := range child(entry, 0).Children {
				if seen[name.Name] {
					c.report(CodeDuplicateName, "project.capabilities."+name.Name, name, "this capability name appears more than once")
					continue
				}
				seen[name.Name] = true
			}
		}
	}
}

type checker struct {
	file        *File
	declared    map[string]bool
	position    map[string]Token
	diags       []Diagnostic
	currentType string
}

// collect records every named type so a reference can be resolved later.
func (c *checker) collect() {
	for _, block := range c.file.Root.Children {
		if block.Kind != NodeTypesBlock {
			continue
		}
		for _, decl := range block.Children {
			c.declared[decl.Name] = true
			if token := firstToken(decl); token != nil {
				c.position[decl.Name] = *token
			}
		}
	}
}

// names checks the case rule each position requires.
func (c *checker) names() {
	for _, block := range c.file.Root.Children {
		switch block.Kind {
		case NodeTypesBlock:
			for _, decl := range block.Children {
				if !upperCamel.MatchString(decl.Name) {
					c.reportAt(CodeInvalidName, decl.Path, decl.NameRange, "type names use UpperCamelCase")
				}
			}
		}
	}
}

// types resolves named references, checks for cycles, and validates output uses.
func (c *checker) types() {
	graph := map[string][]string{}
	optionalTypes := map[string]bool{}
	var outputRefs []*Node
	var walk func(node *Node, output bool)
	walk = func(node *Node, output bool) {
		output = output || node.Kind == NodeResult
		if node.Optional && c.currentType != "" {
			optionalTypes[c.currentType] = true
		}
		if node.Kind == NodeTypeRef && !builtinTypes[node.Name] && !isKeywordType(node.Name) {
			if !c.declared[node.Name] {
				c.report(CodeUnknownType, node.Path, node, "unknown type")
			} else if current := c.currentType; current != "" {
				graph[current] = append(graph[current], node.Name)
			} else if output {
				outputRefs = append(outputRefs, node)
			}
		}
		for _, child := range node.Children {
			walk(child, output)
		}
	}
	for _, block := range c.file.Root.Children {
		switch block.Kind {
		case NodeTypesBlock:
			for _, decl := range block.Children {
				c.currentType = decl.Name
				for _, child := range decl.Children {
					walk(child, false)
				}
			}
		case NodeServicesBlock:
			// An operation names types too, and an unknown one must not wait for
			// the generator to fail.
			c.currentType = ""
			walk(block, false)
		case NodeStreamsBlock:
			// Stream fields reuse operation type expressions, so named types
			// referenced inside `fields:` resolve against the same type table.
			c.currentType = ""
			for _, stream := range block.Children {
				for _, entry := range stream.Children {
					if entry.Name == "fields" {
						walk(entry, false)
					}
				}
			}
		}
	}
	c.currentType = ""
	for name := range graph {
		if reachable(graph, name, func(next string) bool { return next == name }, map[string]bool{}) {
			c.report(CodeCyclicType, "types."+name, nil, "a named type cannot refer to itself")
		}
	}
	if len(optionalTypes) == 0 {
		return
	}
	for _, ref := range outputRefs {
		hasOptional, checked := optionalTypes[ref.Name]
		if !checked {
			hasOptional = reachable(graph, ref.Name, func(next string) bool { return optionalTypes[next] }, map[string]bool{})
			optionalTypes[ref.Name] = hasOptional
		}
		if hasOptional {
			c.reportAt(CodeInvalidModifier, ref.Path, ref.Range, "this type has optional fields and can only be used as input")
		}
	}
}

func reachable(graph map[string][]string, from string, matches func(string) bool, seen map[string]bool) bool {
	for _, next := range graph[from] {
		if matches(next) {
			return true
		}
		if seen[next] {
			continue
		}
		seen[next] = true
		if reachable(graph, next, matches, seen) {
			return true
		}
	}
	return false
}

func isKeywordType(name string) bool {
	switch name {
	case "Page", "map", "union":
		return true
	}
	return false
}

func firstToken(node *Node) *Token {
	if len(node.Tokens) != 0 {
		return &node.Tokens[0]
	}
	for _, child := range node.Children {
		if token := firstToken(child); token != nil {
			return token
		}
	}
	return nil
}

func (c *checker) report(code, path string, node *Node, message string) {
	var token Token
	if node != nil {
		if found := firstToken(node); found != nil {
			token = *found
		} else {
			token = Token{Line: node.Range.Start.Line, Column: node.Range.Start.Column}
		}
	} else if found, ok := c.position[strings.TrimPrefix(path, "types.")]; ok {
		token = found
	}
	end := Pos{Line: token.Line, Column: token.Column + max(1, token.width())}
	c.diags = append(c.diags, Diagnostic{
		Code: code, Severity: "error", Path: path, Message: message,
		Range: Range{Start: Pos{Line: token.Line, Column: token.Column}, End: end},
	})
}

// reportAt reports a diagnostic at an explicit source range.
func (c *checker) reportAt(code, path string, at Range, message string) {
	c.diags = append(c.diags, Diagnostic{Code: code, Severity: "error", Path: path, Message: message, Range: at})
}

const (
	maxStreamsPerFile   = 64
	maxStreamFields     = 128
	maxStreamFieldDepth = 8
	minStreamRetention  = 1
	maxStreamRetention  = 3650
)

var reservedStreamEnvelopeFields = map[string]bool{
	"event_id":        true,
	"timestamp":       true,
	"event_date":      true,
	"organization_id": true,
	"project_id":      true,
	"environment_id":  true,
	"release_id":      true,
}

func isReservedStreamIdent(name string) bool {
	return name == "constructor" || name == "prototype"
}

type recordResolveStatus int

const (
	recordResolved recordResolveStatus = iota
	recordNotRecord
	recordUnknownType
	recordCyclicType
)

func resolveRecordTypeStatus(node *Node, types map[string]*Node) (*Node, recordResolveStatus) {
	visited := map[string]bool{}
	for node != nil && node.Kind == NodeTypeRef {
		if builtinTypes[node.Name] || isKeywordType(node.Name) {
			return nil, recordNotRecord
		}
		if visited[node.Name] {
			return nil, recordCyclicType
		}
		visited[node.Name] = true
		declared := types[node.Name]
		if declared == nil {
			return nil, recordUnknownType
		}
		node = fullType(declared)
	}
	if node == nil || node.Kind != NodeTypeRecord {
		return nil, recordNotRecord
	}
	return node, recordResolved
}

// checkStreams validates every streams block against the language's single
// source of stream declaration rules. Check calls it during Parse (so the LSP
// and chik check surface diagnostics with .chik source spans), and ToYAML calls
// it before rendering so invalid streams can never render to YAML.
func checkStreams(file *File, types map[string]*Node, forRender bool) []Diagnostic {
	var diags []Diagnostic
	report := func(code, path string, at Range, message string) {
		diags = append(diags, Diagnostic{
			Code:     code,
			Severity: "error",
			File:     file.Path,
			Path:     path,
			Range:    at,
			Message:  message,
		})
	}
	for _, block := range file.Root.Children {
		if block.Kind != NodeStreamsBlock {
			continue
		}
		seenStreams := map[string]bool{}
		seenTables := map[string]string{}
		for index, stream := range block.Children {
			if stream.Kind != NodeStream {
				report(CodeExpectedName, stream.Path, stream.Range, "expected a named stream block")
				continue
			}
			if index >= maxStreamsPerFile {
				report(CodeOutsideBeta, stream.Path, stream.NameRange, fmt.Sprintf("at most %d streams may be declared", maxStreamsPerFile))
			}
			nameValid := true
			if !lowerSnake.MatchString(stream.Name) || len(stream.Name) > 32 {
				nameValid = false
				report(CodeInvalidName, stream.Path, stream.NameRange, "stream names must be lower_snake_case identifiers of at most 32 characters")
			} else if isReservedStreamIdent(stream.Name) {
				nameValid = false
				report(CodeReservedName, stream.Path, stream.NameRange, fmt.Sprintf("stream name %q is reserved", stream.Name))
			}
			if seenStreams[stream.Name] {
				report(CodeDuplicateName, stream.Path, stream.NameRange, "this stream name appears more than once")
			}
			seenStreams[stream.Name] = true

			seenKeys := map[string]bool{}
			effectiveTable := ""
			if nameValid {
				effectiveTable = stream.Name
			}
			tableRange := stream.NameRange
			tablePath := stream.Path
			var fieldsEntry *Node

			for _, entry := range stream.Children {
				if seenKeys[entry.Name] {
					report(CodeDuplicateName, entry.Path, entry.Range, fmt.Sprintf("%s is declared twice", entry.Name))
					continue
				}
				seenKeys[entry.Name] = true
				switch entry.Name {
				case "table":
					value := child(entry, 0)
					if value == nil || value.Kind != NodeTypeRef || len(value.Tokens) != 1 || value.Tokens[0].Kind != String ||
						!lowerSnake.MatchString(value.Tokens[0].Text) || len(value.Tokens[0].Text) > 63 {
						effectiveTable = ""
						report(CodeInvalidName, entry.Path, entry.Range, "table must be a quoted lower_snake_case string of at most 63 characters")
					} else if isReservedStreamIdent(value.Tokens[0].Text) {
						effectiveTable = ""
						report(CodeReservedName, entry.Path, entry.Range, fmt.Sprintf("table name %q is reserved", value.Tokens[0].Text))
					} else {
						effectiveTable = value.Tokens[0].Text
						tableRange = entry.Range
						tablePath = entry.Path
					}
				case "partition_by":
					list := child(entry, 0)
					if list == nil || list.Kind != NodeTypeList || len(list.Children) != 2 {
						report(CodeOutsideBeta, entry.Path, entry.Range, `partition_by must be ["organization_id", "event_date"]`)
						continue
					}
					first, second := list.Children[0], list.Children[1]
					validFirst := first != nil && first.Kind == NodeTypeRef && len(first.Tokens) == 1 &&
						first.Tokens[0].Kind == String && first.Tokens[0].Text == "organization_id"
					validSecond := second != nil && second.Kind == NodeTypeRef && len(second.Tokens) == 1 &&
						second.Tokens[0].Kind == String && second.Tokens[0].Text == "event_date"
					if !validFirst || !validSecond {
						report(CodeOutsideBeta, entry.Path, entry.Range, `partition_by must be ["organization_id", "event_date"]`)
					}
				case "retention_days":
					value := child(entry, 0)
					if value == nil || value.Kind != NodeTypeRef || len(value.Tokens) != 1 || value.Tokens[0].Kind != Number {
						report(CodeOutsideBeta, entry.Path, entry.Range, "retention_days must be an integer between 1 and 3650")
						continue
					}
					days, err := strconv.Atoi(value.Tokens[0].Text)
					if err != nil || days < minStreamRetention || days > maxStreamRetention {
						report(CodeOutsideBeta, entry.Path, entry.Range, "retention_days must be an integer between 1 and 3650")
					}
				case "fields":
					fieldsEntry = entry
				default:
					report(CodeInvalidName, entry.Path, entry.Range, fmt.Sprintf("unknown stream setting %q", entry.Name))
				}
			}

			if effectiveTable != "" {
				if prior, exists := seenTables[effectiveTable]; exists {
					report(CodeDuplicateName, tablePath, tableRange, fmt.Sprintf("table %q is already used by stream %q", effectiveTable, prior))
				} else {
					seenTables[effectiveTable] = stream.Name
				}
			}
			if !seenKeys["retention_days"] {
				report(CodeExpectedName, stream.Path+".retention_days", stream.NameRange, "retention_days is required")
			}
			if !seenKeys["fields"] {
				report(CodeExpectedName, stream.Path+".fields", stream.NameRange, "fields is required")
				continue
			}
			record, status := resolveRecordTypeStatus(fullType(fieldsEntry), types)
			switch status {
			case recordUnknownType, recordCyclicType:
				if forRender {
					report(CodeEmptyRecord, fieldsEntry.Path, fieldsEntry.Range, "fields must be a non-empty record type")
				}
				continue
			case recordNotRecord:
				report(CodeEmptyRecord, fieldsEntry.Path, fieldsEntry.Range, "fields must be a non-empty record type (lists and scalar types are not allowed)")
				continue
			}
			if len(record.Children) == 0 {
				report(CodeEmptyRecord, fieldsEntry.Path, fieldsEntry.Range, "fields must be a non-empty record type")
				continue
			}
			totalFields := 0
			checkStreamRecordFields(file, types, record, fieldsEntry.Path, 1, true, &totalFields, forRender, &diags)
		}
	}
	return diags
}

func checkStreamRecordFields(file *File, types map[string]*Node, record *Node, path string, depth int, topLevel bool, total *int, forRender bool, diags *[]Diagnostic) {
	report := func(code, diagPath string, at Range, message string) {
		*diags = append(*diags, Diagnostic{
			Code:     code,
			Severity: "error",
			File:     file.Path,
			Path:     diagPath,
			Range:    at,
			Message:  message,
		})
	}
	if depth > maxStreamFieldDepth {
		report(CodeOutsideBeta, path, record.Range, fmt.Sprintf("nesting depth exceeds %d", maxStreamFieldDepth))
		return
	}
	if len(record.Children) == 0 {
		report(CodeEmptyRecord, path, record.Range, "must declare at least one field")
		return
	}
	seen := map[string]bool{}
	for _, field := range record.Children {
		fieldPath := path + "." + field.Name
		*total++
		if *total > maxStreamFields {
			report(CodeOutsideBeta, fieldPath, field.Range, fmt.Sprintf("total field count exceeds %d", maxStreamFields))
		}
		if seen[field.Name] {
			report(CodeDuplicateName, fieldPath, field.Range, fmt.Sprintf("field %q is declared twice", field.Name))
		}
		seen[field.Name] = true
		if !lowerSnake.MatchString(field.Name) || len(field.Name) > 32 {
			report(CodeInvalidName, fieldPath, field.Range, fmt.Sprintf("field name %q must be a lower_snake_case identifier of at most 32 characters", field.Name))
		} else if isReservedStreamIdent(field.Name) {
			report(CodeReservedName, fieldPath, field.Range, fmt.Sprintf("field name %q is reserved", field.Name))
		} else if topLevel && reservedStreamEnvelopeFields[field.Name] {
			report(CodeReservedName, fieldPath, field.Range, fmt.Sprintf("field name %q is reserved for the stream envelope", field.Name))
		}
		if field.Default != nil {
			report(CodeInvalidModifier, fieldPath, field.Default.Range, "default values are not allowed on stream fields")
		}
		typ := fullType(field)
		if typ == nil {
			continue
		}
		if typ.Kind == NodeTypeNullable {
			typ = innerType(typ)
			if typ == nil {
				continue
			}
		}
		switch typ.Kind {
		case NodeTypeList:
			elem := innerType(typ)
			if elem == nil {
				report(CodeOutsideBeta, fieldPath, typ.Range, "stream list fields must declare object items")
				continue
			}
			elemRecord, status := resolveRecordTypeStatus(elem, types)
			switch status {
			case recordUnknownType, recordCyclicType:
				if forRender {
					report(CodeOutsideBeta, fieldPath, typ.Range, "stream list fields must declare object items")
				}
			case recordNotRecord:
				report(CodeOutsideBeta, fieldPath, typ.Range, "stream list fields must declare object items")
			default:
				checkStreamRecordFields(file, types, elemRecord, fieldPath+".items", depth+1, false, total, forRender, diags)
			}
		case NodeTypeRecord:
			checkStreamRecordFields(file, types, typ, fieldPath+".fields", depth+1, false, total, forRender, diags)
		case NodeTypeRef:
			switch typ.Name {
			case "id", "string", "timestamp":
			default:
				resolved, status := resolveRecordTypeStatus(typ, types)
				switch status {
				case recordResolved:
					checkStreamRecordFields(file, types, resolved, fieldPath+".fields", depth+1, false, total, forRender, diags)
				case recordUnknownType, recordCyclicType:
					if forRender {
						report(CodeOutsideBeta, fieldPath, typ.Range, fmt.Sprintf("unsupported stream field type %q", typ.Name))
					}
				default:
					report(CodeOutsideBeta, fieldPath, typ.Range, fmt.Sprintf("unsupported stream field type %q", typ.Name))
				}
			}
		default:
			report(CodeOutsideBeta, fieldPath, typ.Range, "unsupported stream field type")
		}
	}
}
