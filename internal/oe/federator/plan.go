// SPDX-License-Identifier: Apache-2.0
// Copyright (c) 2026 Lanka Software Foundation

package federator

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/openndx/openndx/internal/oe/federator/operation"
	"github.com/openndx/openndx/internal/oe/pkg/graphql"
	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/formatter"
)

// Plan is the set of provider operations that answer a normalized consumer
// operation, and how each consumer field maps back to them. Prepare makes one
// and Execute runs it.
type Plan struct {
	// op is the normalized consumer operation the plan answers.
	op *operation.Operation
	// fetches run in parallel: every fetch depends only on the consumer's arguments.
	fetches []*fetch
	// sources maps each consumer field that reads provider data directly (a leaf,
	// or a list whose items are read relative to it) to the fetch that serves it.
	sources map[*operation.Field]*fetch
}

// fetch is one provider operation.
type fetch struct {
	schemaID string
	// query is the printed provider operation. It declares one variable per
	// mapped argument, so its text doesn't depend on the argument values.
	query string
	// variables are the values of the operation's variables.
	variables map[string]any
	// fields are the provider field paths the operation reads, in query order.
	fields []string
	// consumerFields are the consumer fields served directly by this fetch, used
	// to place provider errors in the consumer response.
	consumerFields []*operation.Field

	key  string
	root *selectionNode
	args []providerArgument
}

// providerArgument is a mapped argument attached to the provider field at path,
// sent as a variable of type typ.
type providerArgument struct {
	path  string
	name  string
	typ   *ast.Type
	value any
	// encoded is value as JSON, so that a literal and a variable with the same
	// value compare equal.
	encoded string
}

// providerRead is a provider field read for a consumer field.
type providerRead struct {
	field *operation.Field
	path  string
	// list is set for a list field with a selection. Its fetch reads the
	// provider list for its items, so the list takes arguments like any other
	// read, but its items' fields are selected instead of it.
	list bool
}

// elementScope is the provider list whose items the fields inside a consumer list
// field are read from.
type elementScope struct {
	// reads collects the provider fields the items read, for the fetch that
	// serves the list.
	reads *[]providerRead
	// declared is the list's providerField: its items' fields are declared
	// relative to it, or by their last path segment.
	declared string
	// requested is the provider path the list is requested at.
	requested string
}

// buildPlan plans the provider operations for op. Each argument mapping is
// attached only at its target path, for the provider fields read below the
// consumer field that carries it.
func buildPlan(op *operation.Operation, mappings []*graphql.ParsedArgMapping) (*Plan, error) {
	p := &planner{
		bindings: op.BindArguments(mappings),
		plan:     &Plan{op: op, sources: map[*operation.Field]*fetch{}},
		byKey:    map[string]*fetch{},
	}
	if err := p.fields(op.Fields, nil); err != nil {
		return nil, err
	}
	for _, f := range p.plan.fetches {
		f.query, f.variables = f.print()
	}
	return p.plan, nil
}

// ProviderField is a field of a provider schema: the schema's ID and the
// field's dot-separated path in it.
type ProviderField struct {
	SchemaID  string
	FieldName string
}

// Operation returns the normalized consumer operation p answers, with the
// arguments of each of its fields.
func (p *Plan) Operation() *operation.Operation {
	return p.op
}

// RequiredFields returns the provider fields access control must allow before p
// runs: every leaf the plan reads, once.
func (p *Plan) RequiredFields() []ProviderField {
	seen := map[ProviderField]bool{}
	var fields []ProviderField
	for _, f := range p.fetches {
		for _, path := range f.fields {
			field := ProviderField{SchemaID: f.schemaID, FieldName: path}
			if !seen[field] {
				seen[field] = true
				fields = append(fields, field)
			}
		}
	}
	return fields
}

type planner struct {
	bindings []operation.ArgumentBinding
	plan     *Plan
	byKey    map[string]*fetch
}

// fields plans fields. scope is nil outside a provider list.
func (p *planner) fields(fields []*operation.Field, scope *elementScope) error {
	for _, field := range fields {
		if err := p.field(field, scope); err != nil {
			return err
		}
	}
	return nil
}

func (p *planner) field(field *operation.Field, scope *elementScope) error {
	if field.Name == "__typename" {
		return nil
	}
	if strings.HasPrefix(field.Name, "__") {
		return fmt.Errorf("introspection field %s is not supported", field.Name)
	}

	info := field.SourceInfo
	isList := field.Definition.Type.Elem != nil
	switch {
	case scope != nil && info != nil && (isList || len(field.Selections) == 0):
		requested := scope.requested + "." + relativePath(info.ProviderField, scope.declared)
		if isList && len(field.Selections) > 0 {
			*scope.reads = append(*scope.reads, providerRead{field: field, path: requested, list: true})
			return p.fields(field.Selections, &elementScope{reads: scope.reads, declared: info.ProviderField, requested: requested})
		}
		*scope.reads = append(*scope.reads, providerRead{field: field, path: requested})
		return nil

	case scope == nil && info != nil && (isList || len(field.Selections) == 0):
		var reads []providerRead
		if isList && len(field.Selections) > 0 {
			// One fetch serves the whole list, and its items' fields carry
			// arguments for it too, so they are read before the fetch is chosen.
			reads = []providerRead{{field: field, path: info.ProviderField, list: true}}
			scope := &elementScope{reads: &reads, declared: info.ProviderField, requested: info.ProviderField}
			if err := p.fields(field.Selections, scope); err != nil {
				return err
			}
		} else {
			reads = []providerRead{{field: field, path: info.ProviderField}}
		}
		f, err := p.fetchFor(field, reads)
		if err != nil {
			return err
		}
		p.plan.sources[field] = f
		f.consumerFields = append(f.consumerFields, field)
		for _, read := range reads {
			if !read.list {
				f.addField(read.path)
			}
		}
		return nil

	case isList && len(field.Selections) > 0:
		// Without @sourceInfo there is no provider list to read the items from.
		return fmt.Errorf("list field %s has no @sourceInfo, so its items can't be read from a provider",
			strings.Join(field.SchemaPath, "."))

	default:
		// An object field without @sourceInfo, or one whose @sourceInfo only
		// documents its provider object: its fields carry their own sources.
		return p.fields(field.Selections, scope)
	}
}

// fetchFor returns the fetch that serves field, which makes reads: the one for
// its schema with the same mapped arguments, created on first use.
func (p *planner) fetchFor(field *operation.Field, reads []providerRead) (*fetch, error) {
	info := field.SourceInfo
	args, err := p.arguments(field, reads)
	if err != nil {
		return nil, err
	}

	var key strings.Builder
	key.WriteString(info.SchemaID)
	for _, arg := range args {
		key.WriteString("\x00" + arg.path + "\x00" + arg.name + "\x00" + arg.typ.String() + "\x00" + arg.encoded)
	}
	if f, ok := p.byKey[key.String()]; ok {
		return f, nil
	}

	f := &fetch{
		schemaID: info.SchemaID,
		key:      key.String(),
		root:     &selectionNode{},
		args:     args,
	}
	p.byKey[f.key] = f
	p.plan.fetches = append(p.plan.fetches, f)
	return f, nil
}

// arguments returns the mapped arguments of the fetch that serves field, which
// makes reads. Each read takes the bindings for the fetch's schema that are
// carried by its consumer field or an ancestor and whose target path leads to
// the provider field it reads; the first binding for each target path and
// argument wins. One provider query sends one value for each argument, so
// every read below a target path must take the same value for it: a read that
// takes another value, or none, is an error. Only a list makes more than one
// read: one for itself, and one for each list and leaf in its items. The
// result is sorted.
func (p *planner) arguments(field *operation.Field, reads []providerRead) ([]providerArgument, error) {
	type target struct{ path, name string }
	taken := make([]map[target]providerArgument, len(reads))
	var args []providerArgument
	takenBy := map[target]providerRead{}

	bound := make([]*providerArgument, len(p.bindings))
	for i, read := range reads {
		taken[i] = map[target]providerArgument{}
		for b, binding := range p.bindings {
			mapping := binding.Mapping
			if mapping.SchemaID != field.SourceInfo.SchemaID ||
				!isPathPrefix(read.path, mapping.TargetPath) ||
				!hasPrefix(read.field.Path, binding.Field.Path) {
				continue
			}
			id := target{mapping.TargetPath, mapping.TargetArgument}
			if _, ok := taken[i][id]; ok {
				continue
			}
			if bound[b] == nil {
				arg, err := newProviderArgument(binding)
				if err != nil {
					return nil, err
				}
				bound[b] = &arg
			}
			arg := *bound[b]
			taken[i][id] = arg
			if _, ok := takenBy[id]; !ok {
				takenBy[id] = read
				args = append(args, arg)
			}
		}
	}

	for _, arg := range args {
		id := target{arg.path, arg.name}
		for i, read := range reads {
			if !isPathPrefix(read.path, arg.path) {
				continue
			}
			if other, ok := taken[i][id]; !ok || other.encoded != arg.encoded {
				return nil, fmt.Errorf("%s and %s need different values of the provider argument %s(%s:), but one provider query reads the items of list field %s",
					strings.Join(takenBy[id].field.Path, "."), strings.Join(read.field.Path, "."), arg.path, arg.name, strings.Join(field.Path, "."))
			}
		}
	}

	sort.Slice(args, func(i, j int) bool {
		if args[i].path != args[j].path {
			return args[i].path < args[j].path
		}
		return args[i].name < args[j].name
	})
	return args, nil
}

// newProviderArgument returns the provider argument binding maps its value to.
func newProviderArgument(binding operation.ArgumentBinding) (providerArgument, error) {
	mapping := binding.Mapping
	encoded, err := json.Marshal(binding.Value)
	if err != nil {
		return providerArgument{}, fmt.Errorf("argument %s of %s: %w", mapping.TargetArgument, mapping.TargetPath, err)
	}
	typ := mapping.TargetType
	if typ == nil {
		if typ, err = consumerArgType(binding); err != nil {
			return providerArgument{}, err
		}
	}
	return providerArgument{path: mapping.TargetPath, name: mapping.TargetArgument, typ: typ, value: binding.Value, encoded: string(encoded)}, nil
}

// consumerArgType returns the type to declare for a mapping without a
// targetType: the consumer argument's type, made non-null when the value
// isn't null so that it also fits a non-null provider argument.
func consumerArgType(binding operation.ArgumentBinding) (*ast.Type, error) {
	argName := binding.Mapping.SourceArgument
	argDef := binding.Field.Definition.Arguments.ForName(argName)
	if argDef == nil {
		return nil, fmt.Errorf("argument %s of %s has no definition", argName, strings.Join(binding.Field.SchemaPath, "."))
	}
	typ := argDef.Type
	if binding.Value != nil && !typ.NonNull {
		nonNull := *typ
		nonNull.NonNull = true
		typ = &nonNull
	}
	return typ, nil
}

// addField adds the provider field at path to the operation, once.
func (f *fetch) addField(path string) {
	if slices.Contains(f.fields, path) {
		return
	}
	f.fields = append(f.fields, path)
	node := f.root
	for _, name := range strings.Split(path, ".") {
		node = node.child(name)
	}
}

// print returns the provider operation, named "Query" + the schema ID, with
// characters that aren't valid in a GraphQL name replaced by "_", and the values
// of its variables. Each mapped argument is a variable named after the
// argument, with a numeric suffix when the name is already taken.
func (f *fetch) print() (string, map[string]any) {
	var definitions ast.VariableDefinitionList
	var variables map[string]any
	for _, arg := range f.args {
		name := arg.name
		for i := 2; definitions.ForName(name) != nil; i++ {
			name = fmt.Sprintf("%s_%d", arg.name, i)
		}
		if variables == nil {
			variables = map[string]any{}
		}
		variables[name] = arg.value
		definitions = append(definitions, &ast.VariableDefinition{Variable: name, Type: arg.typ})

		node := f.root
		for segment := range strings.SplitSeq(arg.path, ".") {
			node = node.child(segment)
		}
		node.arguments = append(node.arguments, &ast.Argument{Name: arg.name, Value: &ast.Value{Kind: ast.Variable, Raw: name}})
	}

	doc := &ast.QueryDocument{Operations: ast.OperationList{{
		Operation:           ast.Query,
		Name:                "Query" + operationName(f.schemaID),
		VariableDefinitions: definitions,
		SelectionSet:        f.root.selectionSet(),
	}}}
	var buf bytes.Buffer
	formatter.NewFormatter(&buf, formatter.WithIndent("  ")).FormatQueryDocument(doc)
	return strings.TrimSpace(buf.String()), variables
}

// operationName returns id with every character that isn't valid in a GraphQL
// name replaced by "_".
func operationName(id string) string {
	return strings.Map(func(r rune) rune {
		if r == '_' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' {
			return r
		}
		return '_'
	}, id)
}

// selectionNode is a provider field in a fetch's selection tree.
type selectionNode struct {
	name      string
	arguments ast.ArgumentList
	children  []*selectionNode
}

func (n *selectionNode) child(name string) *selectionNode {
	for _, c := range n.children {
		if c.name == name {
			return c
		}
	}
	c := &selectionNode{name: name}
	n.children = append(n.children, c)
	return c
}

func (n *selectionNode) selectionSet() ast.SelectionSet {
	if len(n.children) == 0 {
		return nil
	}
	set := make(ast.SelectionSet, 0, len(n.children))
	for _, c := range n.children {
		set = append(set, &ast.Field{Name: c.name, Arguments: c.arguments, SelectionSet: c.selectionSet()})
	}
	return set
}

// relativePath returns the path of a list item's field, given its declared
// providerField and the list's: the part after the list's path, or, for fields
// declared outside it, the last segment.
func relativePath(path, list string) string {
	if rest, ok := strings.CutPrefix(path, list+"."); ok {
		return rest
	}
	return path[strings.LastIndex(path, ".")+1:]
}

// isPathPrefix reports whether prefix is path or a dot-separated ancestor of it.
func isPathPrefix(path, prefix string) bool {
	return path == prefix || strings.HasPrefix(path, prefix+".")
}

// hasPrefix reports whether prefix is the start of path.
func hasPrefix(path, prefix []string) bool {
	return len(prefix) <= len(path) && slices.Equal(path[:len(prefix)], prefix)
}
