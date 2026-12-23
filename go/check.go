package chiklang

import (
	"fmt"
	"regexp"
	"slices"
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
	e := newExpansion(c.file)
	c.diags = append(c.diags, checkStreams(c.file, e, false)...)
	c.diags = append(c.diags, checkAnalytics(c.file, e, false)...)
	c.diags = append(c.diags, checkSurveys(c.file)...)
	c.diags = append(c.diags, checkSchemaDatabases(c.file)...)
	c.diags = append(c.diags, checkEnums(c.file)...)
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
			value := child(entry, 0)
			if value == nil || value.Kind != NodeTypeRecord {
				continue
			}
			seen := map[string]bool{}
			for _, name := range value.Children {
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
	file          *File
	declared      map[string]bool
	declaredOrder []string
	position      map[string]Token
	diags         []Diagnostic
	currentType   string
}

// collect records every named type so a reference can be resolved later.
func (c *checker) collect() {
	for _, block := range c.file.Root.Children {
		if block.Kind != NodeTypesBlock {
			continue
		}
		for _, decl := range block.Children {
			if !c.declared[decl.Name] {
				c.declaredOrder = append(c.declaredOrder, decl.Name)
			}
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
	seenNodes := map[*Node]bool{}
	var walk func(node *Node, output bool)
	walk = func(node *Node, output bool) {
		if node == nil || seenNodes[node] {
			return
		}
		seenNodes[node] = true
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
		case NodeAnalyticsBlock:
			// Analytics event fields reuse operation type expressions, so named
			// types referenced inside `fields:` resolve against the same type table.
			c.currentType = ""
			for _, section := range block.Children {
				if section.Name != "events" {
					continue
				}
				for _, event := range section.Children {
					for _, entry := range event.Children {
						if entry.Name == "fields" {
							walk(entry, false)
						}
					}
				}
			}
		}
	}
	c.currentType = ""
	for _, name := range c.declaredOrder {
		if len(graph[name]) == 0 {
			continue
		}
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

// isReservedTableName reports whether generated code already uses the name on
// a database handle, so a table of that name cannot be addressed.
func isReservedTableName(name string) bool {
	return name == "transaction"
}

// checkSchemaDatabases validates the named database blocks inside databases { ... }.
// The grammar accepts multiple named databases; this release accepts only main,
// requires main whenever databases is declared, and rejects duplicate main blocks
// and reserved table names.
func checkSchemaDatabases(file *File) []Diagnostic {
	var diags []Diagnostic
	for _, block := range file.Root.Children {
		if block.Kind != NodeSchemaBlock {
			continue
		}
		// An old database { ... } block already carries its own syntax error.
		if block.Name == "database" {
			continue
		}
		mainCount := 0
		for _, db := range block.Children {
			// Stray key: value entries inside databases { ... } lack a NameRange
			// and are already reported by the parser.
			if db.Kind != NodeEntry || db.NameRange.End.Line == 0 {
				continue
			}
			dbPath := "databases." + db.Name
			if db.Name == "main" {
				mainCount++
				if mainCount > 1 {
					diags = append(diags, Diagnostic{
						Code: CodeDuplicateName, Severity: "error", Path: dbPath,
						Message: `database "main" appears more than once`,
						Help:    "merge both main blocks into one",
						Range:   db.NameRange,
					})
				}
			} else {
				diags = append(diags, Diagnostic{
					Code: CodeOutsideBeta, Severity: "error", Path: dbPath,
					Message: fmt.Sprintf("only one database (main) is supported in this project; remove %q", db.Name),
					Help:    "keep only the main database block until multi-database projects are enabled",
					Range:   db.NameRange,
				})
			}
			for _, entry := range db.Children {
				switch entry.Name {
				case "profile":
					if diag := checkEnumValue("databases.profile", "profile", dbPath+".profile", child(entry, 0)); diag != nil {
						diags = append(diags, *diag)
					}
				case "tables":
					if entry.NameRange.End.Line == 0 {
						diags = append(diags, Diagnostic{
							Code: CodeInvalidModifier, Severity: "error", Path: dbPath + ".tables",
							Message: "tables must be a block: tables { ... }",
							Help:    "write tables as a block using { ... }",
							Range:   entry.Range,
						})
						continue
					}
					for _, table := range entry.Children {
						if isReservedTableName(table.Name) {
							start := table.Range.Start
							end := Pos{Line: start.Line, Column: start.Column + len([]rune(table.Name))}
							diags = append(diags, Diagnostic{
								Code: CodeReservedName, Severity: "error", Path: table.Path,
								Message: fmt.Sprintf("table name %q is reserved", table.Name),
								Range:   Range{Start: start, End: end},
							})
						}
						for _, group := range table.Children {
							if group.Name != "columns" {
								continue
							}
							for _, column := range group.Children {
								colPath := table.Path + ".columns." + column.Name
								colVal := child(column, 0)
								if colVal == nil || colVal.Kind != NodeTypeRecord || colVal.Name != "" {
									diags = append(diags, Diagnostic{
										Code: CodeInvalidModifier, Severity: "error", Path: colPath,
										Message: fmt.Sprintf("column %s must be a record", column.Name),
										Help:    "wrap column settings in { ... }, such as { type: id }",
										Range:   column.Range,
									})
									continue
								}
								for _, field := range colVal.Children {
									fieldPath := colPath + "." + field.Name
									fieldVal := child(field, 0)
									switch field.Name {
									case "type":
										if diag := checkEnumValue("databases.column.type", "type", fieldPath, fieldVal); diag != nil {
											diags = append(diags, *diag)
										}
									case "default":
										if fieldVal == nil || fieldVal.Kind != NodeTypeRecord || fieldVal.Name != "" {
											diags = append(diags, Diagnostic{
												Code: CodeInvalidModifier, Severity: "error", Path: fieldPath,
												Message: "default must be a record",
												Help:    "wrap default settings in { ... }, such as { kind: uuid }",
												Range:   field.Range,
											})
											continue
										}
										for _, inner := range fieldVal.Children {
											if inner.Name == "kind" {
												if diag := checkEnumValue("databases.default.kind", "default.kind", fieldPath+".kind", child(inner, 0)); diag != nil {
													diags = append(diags, *diag)
												}
											}
										}
									case "references":
										if fieldVal != nil && fieldVal.Kind == NodeTypeRecord && fieldVal.Name == "" {
											for _, inner := range fieldVal.Children {
												if inner.Name == "auth" {
													if diag := checkEnumValue("databases.references.auth", "references.auth", fieldPath+".auth", child(inner, 0)); diag != nil {
														diags = append(diags, *diag)
													}
												}
											}
										}
									}
								}
							}
						}
					}
				}
			}
		}
		if mainCount == 0 {
			diags = append(diags, Diagnostic{
				Code: CodeExpectedName, Severity: "error", Path: "databases",
				Message: "databases requires a main { ... } block",
				Help:    "add a main { ... } block inside databases { ... }",
				Range:   block.NameRange,
			})
		}
	}
	return diags
}

// checkEnums validates every fixed-choice declaration value and container shape
// (list vs record) across project, clients, auth, and jobs blocks.
// (databases.*, analytics.collection.consent, and surveys.question.type are
// checked alongside their own sections.)
func checkEnums(file *File) []Diagnostic {
	var diags []Diagnostic
	add := func(diag *Diagnostic) {
		if diag != nil {
			diags = append(diags, *diag)
		}
	}
	requireList := func(path, fieldName string, entry *Node) bool {
		value := child(entry, 0)
		if value != nil && value.Kind == NodeTypeList {
			return true
		}
		at := entry.Range
		if value != nil {
			at = value.Range
		}
		diags = append(diags, Diagnostic{
			Code: CodeInvalidModifier, Severity: "error", Path: path, Range: at,
			Message: fmt.Sprintf("%s must be a list", fieldName),
			Help:    "wrap values in [ ... ]",
		})
		return false
	}
	requireRecord := func(path, fieldName string, entry *Node) bool {
		value := child(entry, 0)
		if value != nil && value.Kind == NodeTypeRecord && value.Name == "" {
			return true
		}
		at := entry.Range
		if value != nil {
			at = value.Range
		}
		diags = append(diags, Diagnostic{
			Code: CodeInvalidModifier, Severity: "error", Path: path, Range: at,
			Message: fmt.Sprintf("%s must be a record", fieldName),
			Help:    "wrap entries in { ... }",
		})
		return false
	}
	for _, block := range file.Root.Children {
		switch block.Kind {
		case NodeProjectBlock:
			for _, entry := range block.Children {
				path := "project." + entry.Name
				value := child(entry, 0)
				switch entry.Name {
				case "server":
					add(checkEnumValue("project.server", "server", path, value))
				case "clients":
					if requireList(path, "clients", entry) {
						diags = append(diags, checkEnumList("project.clients", "clients", path, value)...)
					}
				case "secrets":
					requireList(path, "secrets", entry)
				case "storage":
					if requireRecord(path, "storage", entry) {
						for _, pair := range value.Children {
							add(checkEnumValue("project.storage", "storage", path+"."+pair.Name, child(pair, 0)))
						}
					}
				case "kv":
					if requireRecord(path, "kv", entry) {
						for _, pair := range value.Children {
							add(checkEnumValue("project.kv", "kv", path+"."+pair.Name, child(pair, 0)))
						}
					}
				case "ai":
					requireRecord(path, "ai", entry)
				case "vault":
					if value != nil && value.Kind == NodeTypeRecord && value.Name == "" {
						for _, pair := range value.Children {
							add(checkEnumValue("project.vault", "vault", path+"."+pair.Name, child(pair, 0)))
						}
					} else {
						add(checkEnumValue("project.vault", "vault", path, value))
					}
				case "realtime":
					add(checkEnumValue("project.realtime", "realtime", path, value))
				case "capabilities":
					if requireRecord(path, "capabilities", entry) {
						for _, pair := range value.Children {
							add(checkCapabilityValue(path+"."+pair.Name, child(pair, 0), file.Tokens))
						}
					}
				}
			}
		case NodeClientsBlock:
			for _, entry := range block.Children {
				path := "clients." + entry.Name
				if !requireRecord(path, entry.Name, entry) {
					continue
				}
				record := child(entry, 0)
				for _, field := range record.Children {
					fieldPath := path + "." + field.Name
					switch field.Name {
					case "template":
						add(checkEnumValue("clients.template", "template", fieldPath, child(field, 0)))
					case "api":
						add(checkEnumValue("clients.api", "api", fieldPath, child(field, 0)))
					case "auth":
						if requireRecord(fieldPath, "auth", field) {
							for _, inner := range child(field, 0).Children {
								if inner.Name == "redirect_uris" {
									requireList(fieldPath+".redirect_uris", "redirect_uris", inner)
								}
							}
						}
					}
				}
			}
		case NodeAuthBlock:
			for _, entry := range block.Children {
				path := "auth." + entry.Name
				value := child(entry, 0)
				switch entry.Name {
				case "methods":
					if requireList(path, "methods", entry) {
						diags = append(diags, checkEnumList("auth.methods", "methods", path, value)...)
					}
				case "origins":
					requireList(path, "origins", entry)
				case "account_linking":
					add(checkEnumValue("auth.account_linking", "account_linking", path, value))
				case "signup":
					add(checkEnumValue("auth.signup", "signup", path, value))
				case "session":
					requireRecord(path, "session", entry)
				case "vendor":
					requireRecord(path, "vendor", entry)
				case "email":
					if requireRecord(path, "email", entry) {
						for _, field := range value.Children {
							fieldPath := path + "." + field.Name
							switch field.Name {
							case "verification":
								add(checkEnumValue("auth.email.verification", "email.verification", fieldPath, child(field, 0)))
							case "transport":
								add(checkEnumValue("auth.email.transport", "email.transport", fieldPath, child(field, 0)))
							}
						}
					}
				case "rate_limits":
					if requireRecord(path, "rate_limits", entry) {
						for _, field := range value.Children {
							if field.Name != "signup" {
								continue
							}
							fieldPath := path + ".signup"
							signupVal := child(field, 0)
							if signupVal != nil && signupVal.Kind == NodeTypeRecord && signupVal.Name == "" {
								for _, inner := range signupVal.Children {
									if inner.Name == "signal" {
										add(checkEnumValue("auth.rate_limits.signup.signal", "rate_limits.signup.signal", fieldPath+".signal", child(inner, 0)))
									}
								}
							} else {
								add(checkEnumValue("auth.rate_limits.signup", "rate_limits.signup", fieldPath, signupVal))
							}
						}
					}
				}
			}
		case NodeJobsBlock:
			for _, job := range block.Children {
				if job.Kind != NodeJob {
					continue
				}
				for _, entry := range job.Children {
					switch entry.Name {
					case "input":
						requireRecord(job.Path+".input", "input", entry)
					case "schedule":
						if !requireRecord(job.Path+".schedule", "schedule", entry) {
							continue
						}
						record := child(entry, 0)
						for _, field := range record.Children {
							if field.Name == "preset" {
								add(checkEnumValue("jobs.schedule.preset", "preset", job.Path+".schedule.preset", child(field, 0)))
							}
						}
					}
				}
			}
		}
	}
	return diags
}

type recordResolveStatus int

const (
	recordResolved recordResolveStatus = iota
	recordNotRecord
	recordUnknownType
	recordCyclicType
)

type typeResolveStatus int

const (
	typeResolved typeResolveStatus = iota
	typeUnknown
	typeCyclic
)

// resolveTypedField follows named type alias chains and nullable wrappers to
// the end so cycles and unknown types are always classified before applying the
// single-nullable limit on resolved chains.
func resolveTypedField(node *Node, types map[string]*Node) (*Node, int, typeResolveStatus, map[string]bool) {
	seen := map[string]bool{}
	nullable := 0
	for node != nil {
		switch node.Kind {
		case NodeTypeNullable:
			nullable++
			node = innerType(node)
		case NodeTypeRef:
			if builtinTypes[node.Name] || isKeywordType(node.Name) {
				return node, nullable, typeResolved, seen
			}
			if seen[node.Name] {
				return node, nullable, typeCyclic, seen
			}
			seen[node.Name] = true
			declared := types[node.Name]
			if declared == nil {
				return node, nullable, typeUnknown, seen
			}
			node = fullType(declared)
		default:
			return node, nullable, typeResolved, seen
		}
	}
	return nil, nullable, typeResolved, seen
}

func resolveRecordTypeStatus(node *Node, types map[string]*Node) (*Node, recordResolveStatus) {
	return resolveRecordTypeStatusWithSeen(node, types, nil)
}

func resolveRecordTypeStatusWithSeen(node *Node, types map[string]*Node, prior map[string]bool) (*Node, recordResolveStatus) {
	visited := map[string]bool{}
	for name := range prior {
		visited[name] = true
	}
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
func checkStreams(file *File, e *expansion, forRender bool) []Diagnostic {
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
					} else if isReservedStreamIdent(value.Tokens[0].Text) || isReservedTableName(value.Tokens[0].Text) {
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
				if isReservedTableName(effectiveTable) {
					report(CodeReservedName, tablePath, tableRange, fmt.Sprintf("table name %q is reserved", effectiveTable))
				} else if prior, exists := seenTables[effectiveTable]; exists {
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
			record, status := resolveRecordTypeStatus(fullType(fieldsEntry), e.types)
			switch status {
			case recordUnknownType:
				if forRender {
					report(CodeUnknownType, fieldsEntry.Path, fieldsEntry.Range, "unknown type")
				}
				continue
			case recordCyclicType:
				if forRender {
					report(CodeCyclicType, fieldsEntry.Path, fieldsEntry.Range, "a named type cannot refer to itself")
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
			// The expansion's size is remembered, so a use too wide for a
			// stream is refused here, once, instead of the walk counting its
			// way past the limit a field at a time. A cyclic record has no
			// remembered size; the walk reports the cycle itself.
			size := e.size(record)
			if !size.cyclic && size.fields > maxStreamFields {
				report(CodeOutsideBeta, fieldsEntry.Path, fieldsEntry.Range, fmt.Sprintf("total field count exceeds %d", maxStreamFields))
				continue
			}
			if !size.cyclic && !e.charge(e.entryChars(record)) {
				d := expansionDiagnostic(file, fieldsEntry.Path, fieldsEntry.Range)
				report(d.Code, d.Path, d.Range, d.Message)
				continue
			}
			if size.cyclic {
				// A cyclic record keeps the old walk: which field is the
				// cycle depends on the path taken.
				totalFields := 0
				visiting := map[*Node]bool{record: true}
				checkStreamRecordFields(file, e.types, record, fieldsEntry.Path, 1, true, &totalFields, visiting, forRender, &diags)
				continue
			}
			for _, d := range e.checkRecord(file, record, forRender, true, true, 1) {
				report(d.Code, fieldsEntry.Path+d.Path, d.Range, d.Message)
			}
		}
	}
	return diags
}

var (
	streamScalarTypes = map[string]bool{
		"id":        true,
		"string":    true,
		"timestamp": true,
	}
	analyticsScalarTypes = map[string]bool{
		"id":        true,
		"string":    true,
		"timestamp": true,
		"json":      true,
	}
)

// checkTypedFieldType enforces the shared typed-field modifier and type contract
// for streams and analytics events: at most one `?` across the field and any
// alias chain, object-only lists, allowed scalar built-ins (including aliases to
// them, excluding keyword types like Page/map/union), named record references,
// and cycle protection via the active visiting set.
func checkTypedFieldType(
	file *File,
	types map[string]*Node,
	typ *Node,
	fieldPath string,
	kindLabel string,
	allowedScalars map[string]bool,
	visiting map[*Node]bool,
	checkNested func(record *Node, nestedPath string),
	forRender bool,
	diags *[]Diagnostic,
) {
	if typ == nil {
		return
	}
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
	enterNested := func(target *Node, nestedPath string, at Range) {
		if visiting[target] {
			if forRender {
				report(CodeCyclicType, fieldPath, at, "a named type cannot refer to itself")
			}
			return
		}
		visiting[target] = true
		defer delete(visiting, target)
		checkNested(target, nestedPath)
	}
	reportNode := typ
	if typ.Kind == NodeTypeNullable {
		if inner := innerType(typ); inner != nil {
			reportNode = inner
		}
	}
	resolved, nullableCount, resolveStatus, seenAliases := resolveTypedField(typ, types)
	switch resolveStatus {
	case typeUnknown:
		if forRender {
			report(CodeUnknownType, fieldPath, reportNode.Range, "unknown type")
		}
		return
	case typeCyclic:
		if forRender {
			report(CodeCyclicType, fieldPath, reportNode.Range, "a named type cannot refer to itself")
		}
		return
	}
	if resolved == nil {
		return
	}
	if resolved.Kind == NodeTypeList {
		elem := innerType(resolved)
		if elem == nil {
			if nullableCount > 1 {
				report(CodeOutsideBeta, fieldPath, reportNode.Range, "unsupported "+kindLabel+" field type")
				return
			}
			report(CodeOutsideBeta, fieldPath, reportNode.Range, kindLabel+" list fields must declare object items")
			return
		}
		elemRecord, status := resolveRecordTypeStatusWithSeen(elem, types, seenAliases)
		switch status {
		case recordUnknownType:
			if forRender {
				report(CodeUnknownType, fieldPath, reportNode.Range, "unknown type")
			}
			return
		case recordCyclicType:
			if forRender {
				report(CodeCyclicType, fieldPath, reportNode.Range, "a named type cannot refer to itself")
			}
			return
		case recordNotRecord:
			if nullableCount > 1 {
				report(CodeOutsideBeta, fieldPath, reportNode.Range, "unsupported "+kindLabel+" field type")
				return
			}
			report(CodeOutsideBeta, fieldPath, reportNode.Range, kindLabel+" list fields must declare object items")
			return
		default:
			if nullableCount > 1 {
				report(CodeOutsideBeta, fieldPath, reportNode.Range, "unsupported "+kindLabel+" field type")
				return
			}
			enterNested(elemRecord, fieldPath+".items", reportNode.Range)
			return
		}
	}
	if nullableCount > 1 {
		report(CodeOutsideBeta, fieldPath, reportNode.Range, "unsupported "+kindLabel+" field type")
		return
	}
	switch resolved.Kind {
	case NodeTypeRecord:
		enterNested(resolved, fieldPath+".fields", reportNode.Range)
	case NodeTypeRef:
		if allowedScalars[resolved.Name] {
			return
		}
		report(CodeOutsideBeta, fieldPath, reportNode.Range, fmt.Sprintf("unsupported %s field type %q", kindLabel, resolved.Name))
	default:
		report(CodeOutsideBeta, fieldPath, reportNode.Range, "unsupported "+kindLabel+" field type")
	}
}

func checkStreamRecordFields(file *File, types map[string]*Node, record *Node, path string, depth int, topLevel bool, total *int, visiting map[*Node]bool, forRender bool, diags *[]Diagnostic) {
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
		checkTypedFieldType(
			file,
			types,
			fullType(field),
			fieldPath,
			"stream",
			streamScalarTypes,
			visiting,
			func(nested *Node, nestedPath string) {
				checkStreamRecordFields(file, types, nested, nestedPath, depth+1, false, total, visiting, forRender, diags)
			},
			forRender,
			diags,
		)
	}
}

// checkAnalytics validates every analytics block against the language's single
// source of analytics declaration rules. Check calls it during Parse, and
// ToYAML calls it before rendering so invalid analytics blocks never render.
func checkAnalytics(file *File, e *expansion, forRender bool) []Diagnostic {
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
		if block.Kind != NodeAnalyticsBlock {
			continue
		}
		seenSections := map[string]bool{}
		for _, section := range block.Children {
			if seenSections[section.Name] {
				report(CodeDuplicateName, section.Path, section.NameRange, "this analytics section appears more than once")
				continue
			}
			seenSections[section.Name] = true
			switch section.Name {
			case "collection":
				seen := map[string]bool{}
				for _, entry := range section.Children {
					if seen[entry.Name] {
						report(CodeDuplicateName, entry.Path, entry.NameRange, entry.Name+" is declared twice")
						continue
					}
					seen[entry.Name] = true
					switch entry.Name {
					case "events":
						if _, ok := boolValue(child(entry, 0)); !ok {
							report(CodeInvalidModifier, entry.Path, entry.Range, "collection.events must be true or false")
						}
					case "consent":
						if diag := checkEnumValue("analytics.collection.consent", "collection.consent", entry.Path, child(entry, 0)); diag != nil {
							diags = append(diags, Diagnostic{
								Code:     diag.Code,
								Severity: diag.Severity,
								File:     file.Path,
								Path:     diag.Path,
								Range:    diag.Range,
								Message:  diag.Message,
							})
						}
					default:
						report(CodeInvalidModifier, entry.Path, entry.NameRange, "unknown collection setting "+entry.Name)
					}
				}
			case "events":
				seenEvents := map[string]bool{}
				for _, event := range section.Children {
					if event.Kind != NodeAnalyticsEvent {
						report(CodeExpectedName, event.Path, event.Range, "expected a named analytics event block")
						continue
					}
					if !lowerSnake.MatchString(event.Name) {
						report(CodeInvalidName, event.Path, event.NameRange, "analytics event names use lower_snake_case")
					}
					if seenEvents[event.Name] {
						report(CodeDuplicateName, event.Path, event.NameRange, "this analytics event name appears more than once")
					}
					seenEvents[event.Name] = true

					seenKeys := map[string]bool{}
					for _, entry := range event.Children {
						if seenKeys[entry.Name] {
							report(CodeDuplicateName, entry.Path, entry.NameRange, entry.Name+" is declared twice")
							continue
						}
						seenKeys[entry.Name] = true
						switch entry.Name {
						case "from":
							items, ok := stringListValues(child(entry, 0))
							if !ok || len(items) == 0 {
								report(CodeInvalidModifier, entry.Path, entry.Range, "from must be a non-empty list of strings")
								continue
							}
							dup := map[string]bool{}
							for _, item := range items {
								if strings.TrimSpace(item) == "" {
									report(CodeInvalidModifier, entry.Path, entry.Range, "from entries must be non-empty strings")
									break
								}
								if dup[item] {
									report(CodeInvalidModifier, entry.Path, entry.Range, "from repeats "+item)
									break
								}
								dup[item] = true
							}
						case "fields":
							record, status := resolveRecordTypeStatus(fullType(entry), e.types)
							switch status {
							case recordUnknownType:
								if forRender {
									report(CodeUnknownType, entry.Path, entry.Range, "unknown type")
								}
								continue
							case recordCyclicType:
								if forRender {
									report(CodeCyclicType, entry.Path, entry.Range, "a named type cannot refer to itself")
								}
								continue
							case recordNotRecord:
								report(CodeInvalidModifier, entry.Path, entry.Range, "fields must be a non-empty record type")
								continue
							}
							if len(record.Children) == 0 {
								report(CodeInvalidModifier, entry.Path, entry.Range, "fields must be a non-empty record type")
								continue
							}
							// An event's fields share the file's expansion
							// limit, so a type too large to render is refused
							// here instead of walked. A cyclic record has no
							// remembered size; the walk reports the cycle.
							size := e.size(record)
							if !size.cyclic && !e.charge(e.entryChars(record)) {
								d := expansionDiagnostic(file, entry.Path, entry.Range)
								report(d.Code, d.Path, d.Range, d.Message)
								continue
							}
							if size.cyclic {
								visiting := map[*Node]bool{record: true}
								checkAnalyticsRecordFields(file, e.types, record, entry.Path, 1, visiting, forRender, &diags)
								continue
							}
							for _, d := range e.checkRecord(file, record, forRender, false, false, 1) {
								report(d.Code, entry.Path+d.Path, d.Range, d.Message)
							}
						default:
							report(CodeInvalidModifier, entry.Path, entry.NameRange, "unknown analytics event setting "+entry.Name)
						}
					}
					if !seenKeys["from"] {
						report(CodeInvalidModifier, event.Path, event.NameRange, "from is required")
					}
				}
			default:
				report(CodeInvalidModifier, section.Path, section.NameRange, "unknown analytics section "+section.Name)
			}
		}
	}
	return diags
}

func checkAnalyticsRecordFields(file *File, types map[string]*Node, record *Node, path string, depth int, visiting map[*Node]bool, forRender bool, diags *[]Diagnostic) {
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
		if seen[field.Name] {
			report(CodeDuplicateName, fieldPath, field.Range, "field "+field.Name+" is declared twice")
		}
		seen[field.Name] = true
		if !lowerSnake.MatchString(field.Name) {
			report(CodeInvalidName, fieldPath, field.Range, fmt.Sprintf("field name %q must be a lower_snake_case identifier", field.Name))
		}
		if field.Default != nil {
			report(CodeInvalidModifier, fieldPath, field.Default.Range, "default values are not allowed on analytics event fields")
		}
		checkTypedFieldType(
			file,
			types,
			fullType(field),
			fieldPath,
			"analytics event",
			analyticsScalarTypes,
			visiting,
			func(nested *Node, nestedPath string) {
				checkAnalyticsRecordFields(file, types, nested, nestedPath, depth+1, visiting, forRender, diags)
			},
			forRender,
			diags,
		)
	}
}

// checkSurveys validates every surveys block against the language's single
// source of survey declaration rules. Check calls it during Parse, and ToYAML
// calls it before rendering so invalid surveys never render to YAML.
func checkSurveys(file *File) []Diagnostic {
	var diags []Diagnostic
	report := func(path string, at Range, code, message string) {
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
		if block.Kind != NodeSurveysBlock {
			continue
		}
		seenSurveys := map[string]bool{}
		for _, survey := range block.Children {
			if survey.Kind != NodeSurvey {
				report(survey.Path, survey.Range, CodeExpectedName, "expected a named survey block")
				continue
			}
			if !lowerSnake.MatchString(survey.Name) {
				report(survey.Path, survey.NameRange, CodeInvalidName, "survey names use lower_snake_case")
			}
			if seenSurveys[survey.Name] {
				report(survey.Path, survey.NameRange, CodeDuplicateName, "this survey name appears more than once")
			}
			seenSurveys[survey.Name] = true
			checkSurvey(survey, report)
		}
	}
	return diags
}

type surveyReport func(path string, at Range, code, message string)

// surveyLocale is a plain language code. A record key cannot hold a hyphen, so
// a regional tag has no spelling here.
var surveyLocale = regexp.MustCompile(`^[a-z]{2,3}$`)

// surveyValue is a stored choice value. Unlike a name it may start with a
// digit, so a size such as "2_10" is a value.
var surveyValue = regexp.MustCompile(`^[a-z0-9]+(?:_[a-z0-9]+)*$`)

const maxSurveyValue = 32

// surveySettingsOf rejects repeated settings and returns the first of each.
func surveySettingsOf(node *Node, report surveyReport) map[string]*Node {
	seen := map[string]*Node{}
	for _, entry := range node.Children {
		if seen[entry.Name] != nil {
			report(entry.Path, entry.NameRange, CodeDuplicateName, entry.Name+" is declared twice")
			continue
		}
		seen[entry.Name] = entry
	}
	return seen
}

func checkSurvey(survey *Node, report surveyReport) {
	settings := surveySettingsOf(survey, report)
	for _, entry := range survey.Children {
		if settings[entry.Name] != entry {
			continue
		}
		switch entry.Name {
		case "locales", "questions", "text":
		case "show_after":
			v, ok := stringValue(child(entry, 0))
			if !ok || strings.TrimSpace(v) == "" {
				report(entry.Path, entry.Range, CodeInvalidModifier, "show_after must be a non-empty string")
			}
		case "share":
			n, ok := intValue(child(entry, 0))
			if !ok || n < 0 || n > 100 {
				report(entry.Path, entry.Range, CodeInvalidModifier, "share must be an integer between 0 and 100")
			}
		case "once":
			if _, ok := boolValue(child(entry, 0)); !ok {
				report(entry.Path, entry.Range, CodeInvalidModifier, "once must be true or false")
			}
		case "stop_after":
			n, ok := intValue(child(entry, 0))
			if !ok || n < 1 {
				report(entry.Path, entry.Range, CodeInvalidModifier, "stop_after must be an integer of at least 1")
			}
		default:
			report(entry.Path, entry.NameRange, CodeInvalidModifier, "unknown survey setting "+entry.Name)
		}
	}

	var locales []string
	if entry := settings["locales"]; entry == nil {
		report(survey.Path, survey.NameRange, CodeInvalidModifier, "locales is required")
	} else {
		items, ok := stringListValues(child(entry, 0))
		seen := map[string]bool{}
		for _, item := range items {
			ok = ok && surveyLocale.MatchString(item) && !seen[item]
			seen[item] = true
		}
		if !ok || len(items) == 0 {
			report(entry.Path, entry.Range, CodeInvalidModifier, `locales must be a non-empty list of unique language codes such as "en"`)
		} else {
			locales = items
		}
	}

	if entry := settings["text"]; entry != nil {
		checkSurveyFormTexts(entry, locales, report)
	}

	questions := settings["questions"]
	if questions == nil || len(questions.Children) == 0 {
		report(survey.Path, survey.NameRange, CodeInvalidModifier, "questions is required and needs at least one question")
		return
	}
	required := false
	seen := map[string]bool{}
	for _, question := range questions.Children {
		if question.Kind != NodeSurveyQuestion {
			report(questions.Path, questions.Range, CodeExpectedName, "questions holds named question blocks")
			continue
		}
		if !lowerSnake.MatchString(question.Name) {
			report(question.Path, question.NameRange, CodeInvalidName, "question names use lower_snake_case")
		}
		if seen[question.Name] {
			report(question.Path, question.NameRange, CodeDuplicateName, "this question name appears more than once")
		}
		seen[question.Name] = true
		if checkSurveyQuestion(question, locales, report) {
			required = true
		}
	}
	if !required {
		return
	}
	for _, name := range []string{"share", "stop_after"} {
		if entry := settings[name]; entry != nil {
			report(entry.Path, entry.Range, CodeInvalidModifier, name+" cannot be used when a question is required")
		}
	}
}

// checkSurveyQuestion reports whether the question is required.
func checkSurveyQuestion(question *Node, locales []string, report surveyReport) bool {
	settings := surveySettingsOf(question, report)
	kind, required := "", false
	for _, entry := range question.Children {
		if settings[entry.Name] != entry {
			continue
		}
		switch entry.Name {
		case "type":
			if diag := checkEnumValue("surveys.question.type", "type", entry.Path, child(entry, 0)); diag != nil {
				report(diag.Path, diag.Range, diag.Code, diag.Message)
				continue
			}
			v, _ := enumValue(child(entry, 0))
			kind = v
		case "required":
			v, ok := boolValue(child(entry, 0))
			if !ok {
				report(entry.Path, entry.Range, CodeInvalidModifier, "required must be true or false")
			}
			required = v
		case "question":
			checkSurveyText(entry, child(entry, 0), locales, report)
		case "labels":
			value := child(entry, 0)
			if value == nil || value.Kind != NodeTypeList || len(value.Children) != 2 {
				report(entry.Path, entry.Range, CodeInvalidModifier, "labels must be a list of two texts, one for each end of the scale")
				continue
			}
			for _, label := range value.Children {
				checkSurveyText(entry, label, locales, report)
			}
		case "choices":
			checkSurveyChoices(entry, locales, report)
		default:
			report(entry.Path, entry.NameRange, CodeInvalidModifier, "unknown question setting "+entry.Name)
		}
	}
	for _, name := range []string{"type", "question"} {
		if settings[name] == nil {
			report(question.Path, question.NameRange, CodeInvalidModifier, name+" is required")
		}
	}
	if kind == "choice" && settings["choices"] == nil {
		report(question.Path, question.NameRange, CodeInvalidModifier, "choices is required when type is choice")
	}
	if entry := settings["labels"]; entry != nil && kind != "" && kind != "score" {
		report(entry.Path, entry.Range, CodeInvalidModifier, "labels is only valid when type is score")
	}
	if entry := settings["choices"]; entry != nil && kind != "" && kind != "choice" {
		report(entry.Path, entry.Range, CodeInvalidModifier, "choices is only valid when type is choice")
	}
	return required
}

// surveyFormTexts are the texts of the survey form itself.
var surveyFormTexts = []string{"send", "dismiss", "other", "failed"}

// checkSurveyFormTexts holds every written form text to the rule of a question.
// A text that is not written keeps its default.
func checkSurveyFormTexts(entry *Node, locales []string, report surveyReport) {
	value := child(entry, 0)
	if value == nil || value.Kind != NodeTypeRecord || value.Name != "" {
		report(entry.Path, entry.Range, CodeInvalidModifier, `text holds send, dismiss, other and failed, such as {send: {en: "..."}}`)
		return
	}
	settings := surveySettingsOf(value, report)
	for _, setting := range value.Children {
		if settings[setting.Name] != setting {
			continue
		}
		if !slices.Contains(surveyFormTexts, setting.Name) {
			report(setting.Path, setting.NameRange, CodeInvalidModifier, "unknown survey text "+setting.Name)
			continue
		}
		checkSurveyText(setting, child(setting, 0), locales, report)
	}
}

// checkSurveyText requires one non-blank string for every declared locale.
func checkSurveyText(entry, value *Node, locales []string, report surveyReport) {
	ok := value != nil && value.Kind == NodeTypeRecord && value.Name == "" && len(value.Children) != 0
	seen := map[string]bool{}
	if ok {
		for _, text := range value.Children {
			v, isString := stringValue(child(text, 0))
			ok = ok && isString && strings.TrimSpace(v) != "" && !seen[text.Name]
			seen[text.Name] = true
		}
	}
	if ok && len(locales) != 0 {
		ok = len(seen) == len(locales)
		for _, locale := range locales {
			ok = ok && seen[locale]
		}
	}
	if !ok {
		report(entry.Path, entry.Range, CodeInvalidModifier, entry.Name+` needs one non-empty string for each of locales, such as {en: "..."}`)
	}
}

func checkSurveyChoices(entry *Node, locales []string, report surveyReport) {
	list := child(entry, 0)
	if list == nil || list.Kind != NodeTypeList || len(list.Children) < 2 {
		report(entry.Path, entry.Range, CodeInvalidModifier, "choices must be a list of at least two choices")
		return
	}
	values := map[string]bool{}
	others := 0
	for _, choice := range list.Children {
		if choice.Kind != NodeTypeRecord || choice.Name != "" {
			report(entry.Path, choice.Range, CodeInvalidModifier, `each choice is {value: "...", label: {...}}`)
			continue
		}
		settings := surveySettingsOf(choice, report)
		for _, setting := range choice.Children {
			if settings[setting.Name] != setting {
				continue
			}
			switch setting.Name {
			case "value":
				v, ok := stringValue(child(setting, 0))
				if !ok || len(v) > maxSurveyValue || !surveyValue.MatchString(v) || values[v] {
					report(entry.Path, choice.Range, CodeInvalidModifier, "choice values are unique strings of lowercase letters, digits and underscores, at most 32 characters")
					continue
				}
				values[v] = true
			case "label":
				checkSurveyText(setting, child(setting, 0), locales, report)
			case "other":
				v, ok := boolValue(child(setting, 0))
				if !ok {
					report(entry.Path, choice.Range, CodeInvalidModifier, "other must be true or false")
				}
				if v {
					others++
				}
			default:
				report(entry.Path, choice.Range, CodeInvalidModifier, "unknown choice setting "+setting.Name)
			}
		}
		if settings["value"] == nil || settings["label"] == nil {
			report(entry.Path, choice.Range, CodeInvalidModifier, "each choice needs value and label")
		}
	}
	if others > 1 {
		report(entry.Path, entry.Range, CodeInvalidModifier, "only one choice may set other: true")
	}
}

func stringValue(node *Node) (string, bool) {
	if node == nil || node.Kind != NodeTypeRef || len(node.Tokens) != 1 || node.Tokens[0].Kind != String {
		return "", false
	}
	return node.Tokens[0].Text, true
}

func boolValue(node *Node) (bool, bool) {
	if node == nil || node.Kind != NodeTypeRef || len(node.Tokens) != 1 || node.Tokens[0].Kind != Ident {
		return false, false
	}
	switch node.Tokens[0].Text {
	case "true":
		return true, true
	case "false":
		return false, true
	}
	return false, false
}

func intValue(node *Node) (int64, bool) {
	if node == nil || node.Kind != NodeTypeRef || len(node.Tokens) != 1 || node.Tokens[0].Kind != Number {
		return 0, false
	}
	raw := node.Tokens[0].Text
	if strings.Contains(raw, ".") {
		return 0, false
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return 0, false
	}
	return n, true
}

func stringListValues(node *Node) ([]string, bool) {
	if node == nil || node.Kind != NodeTypeList {
		return nil, false
	}
	items := make([]string, 0, len(node.Children))
	for _, item := range node.Children {
		v, ok := stringValue(item)
		if !ok {
			return nil, false
		}
		items = append(items, v)
	}
	return items, true
}
