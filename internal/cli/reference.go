package cli

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"path"
	"reflect"
	"strings"

	"github.com/petiolepro/petiole-cli/internal/folder"
)

// ReferenceSchema is the version of the reference's shape. It changes
// when a field is taken away or changes its meaning, not when one is
// added.
const ReferenceSchema = 1

// Reference is petiole written out for the platform's docs, which pin a
// release's and render their command line's pages from it: its commands
// and their flags, its exit codes, the variables a user may set, and the
// files written beside the photos with the table's columns. Every part is
// read from what the binary runs with.
type Reference struct {
	Schema      int            `json:"schema"`
	Name        string         `json:"name"`
	Version     string         `json:"version"`
	Commands    []CommandRef   `json:"commands"`
	ExitCodes   []ExitCode     `json:"exitCodes"`
	Environment []Variable     `json:"environment"`
	Files       []FileRef      `json:"files"`
	Table       TableReference `json:"table"`
	Lines       LinesReference `json:"lines"`
}

// LinesReference is petiole measure --json: the version of its lines,
// and each event with its fields.
type LinesReference struct {
	Schema  int       `json:"schema"`
	Command string    `json:"command"`
	Events  []LineRef `json:"events"`
}

// LineRef is an event of petiole measure --json.
type LineRef struct {
	Event  string     `json:"event"`
	About  string     `json:"about"`
	Fields []FieldRef `json:"fields"`
}

// FieldRef is a field of a line: its name, its JSON type, and whether a
// line may leave it out.
type FieldRef struct {
	Name     string `json:"name"`
	Type     string `json:"type"`
	Optional bool   `json:"optional,omitempty"`
}

// CommandRef is a command in the reference.
type CommandRef struct {
	// Name is "" for petiole alone.
	Name      string     `json:"name"`
	Aliases   []string   `json:"aliases,omitempty"`
	Usage     string     `json:"usage"`
	Arguments string     `json:"arguments,omitempty"`
	Summary   string     `json:"summary"`
	Flags     []FlagRef  `json:"flags"`
	ExitCodes []ExitCode `json:"exitCodes,omitempty"`
}

// FlagRef is a flag of a command.
type FlagRef struct {
	// Name is without its dashes; both - and -- are taken.
	Name string `json:"name"`
	// Type is boolean, integer or string.
	Type string `json:"type"`
	// Value names what the flag takes, as the usage does; "" for a boolean.
	Value string `json:"value,omitempty"`
	// Default is left out when it is the type's zero.
	Default string `json:"default,omitempty"`
	About   string `json:"about"`
}

// FileRef is a file or a folder written beside the photos.
type FileRef struct {
	Path  string `json:"path"`
	About string `json:"about"`
}

// TableReference is the table of results and its columns.
type TableReference struct {
	Path    string          `json:"path"`
	Columns []folder.Column `json:"columns"`
}

// NewReference is petiole's reference, for the release version.
func NewReference(version string) Reference {
	reference := Reference{
		Schema:      ReferenceSchema,
		Name:        "petiole",
		Version:     version,
		ExitCodes:   ExitCodes,
		Environment: Environment,
		Files: []FileRef{
			{Path: path.Join(folder.Out, folder.RecordName), About: "what was sent: each photo's content digest, its analysis or batch, and how it ended, so the next run sends only the new photos, those changed since, and those whose analysis failed"},
			{Path: path.Join(folder.Out, folder.TableName), About: "the table of results, written whole after every run: a row a leaf of each photo measured, and a row for each photo not measured, with why"},
			{Path: path.Join(folder.Out, folder.MarkedDir) + "/", About: fmt.Sprintf("each photo measured, the right way up, at most %d pixels a side, each leaf outlined and numbered as in the table", folder.MarkedLongest)},
			{Path: path.Join(folder.OutOf("<workflow>"), folder.RecordName), About: "what was sent of a workflow other than " + folder.LeafArea + ", with --workflow: as " + path.Join(folder.Out, folder.RecordName) + " is of " + folder.LeafArea + ", with each photo's objects as its result held them, but their outlines"},
			{Path: path.Join(folder.OutOf("<workflow>"), folder.TableName), About: "the table of results of a workflow other than " + folder.LeafArea + ", written whole after every run: " + objectTableWords()},
		},
		Table: TableReference{Path: path.Join(folder.Out, folder.TableName), Columns: folder.Columns},
		Lines: LinesReference{Schema: LinesSchema, Command: "petiole measure --json"},
	}
	for _, kind := range Lines {
		reference.Lines.Events = append(reference.Lines.Events, LineRef{Event: kind.Event, About: kind.About, Fields: fieldsOf(reflect.TypeOf(kind.shape))})
	}
	for _, command := range Commands() {
		set, _ := command.flagSet(io.Discard)
		ref := CommandRef{
			Name:      command.Name,
			Aliases:   command.Aliases,
			Usage:     command.synopsis(set),
			Arguments: command.Args,
			Summary:   strings.ReplaceAll(command.Summary, "\n", " "),
			Flags:     []FlagRef{},
			ExitCodes: command.Exits,
		}
		set.VisitAll(func(f *flag.Flag) {
			value, about := flag.UnquoteUsage(f)
			flagRef := FlagRef{Name: f.Name, Type: flagType(f), Value: value, About: about}
			if !zero(f) {
				flagRef.Default = f.DefValue
			}
			ref.Flags = append(ref.Flags, flagRef)
		})
		reference.Commands = append(reference.Commands, ref)
	}

	return reference
}

// fieldsOf are the JSON fields of a line's type, those of the types it
// embeds among them, in their order.
func fieldsOf(typ reflect.Type) []FieldRef {
	var fields []FieldRef
	for i := range typ.NumField() {
		field := typ.Field(i)
		if field.Anonymous {
			fields = append(fields, fieldsOf(field.Type)...)
			continue
		}
		name, options, _ := strings.Cut(field.Tag.Get("json"), ",")
		if name == "" || name == "-" {
			continue
		}
		fields = append(fields, FieldRef{Name: name, Type: jsonType(field.Type), Optional: strings.Contains(options, "omitempty")})
	}

	return fields
}

// jsonType is the JSON type a Go type is written as.
func jsonType(typ reflect.Type) string {
	switch typ.Kind() {
	case reflect.Pointer:
		return jsonType(typ.Elem())
	case reflect.String:
		return "string"
	case reflect.Bool:
		return "boolean"
	case reflect.Int, reflect.Int64:
		return "integer"
	case reflect.Float64:
		return "number"
	case reflect.Slice:
		return "array"
	}

	return "object"
}

// WriteReference writes petiole's reference for the release version as
// JSON, the same for the same commit.
func WriteReference(w io.Writer, version string) error {
	encoder := json.NewEncoder(w)
	encoder.SetIndent("", "  ")
	encoder.SetEscapeHTML(false)

	return encoder.Encode(NewReference(version))
}

func flagType(f *flag.Flag) string {
	getter, ok := f.Value.(flag.Getter)
	if !ok {
		panic("petiole: flag --" + f.Name + " has no type the reference knows")
	}
	switch getter.Get().(type) {
	case bool:
		return "boolean"
	case int, int64, uint, uint64:
		return "integer"
	case string:
		return "string"
	}
	panic("petiole: flag --" + f.Name + " has no type the reference knows")
}

// zero says whether a flag's default is its type's zero, which the usage
// leaves unsaid too.
func zero(f *flag.Flag) bool {
	switch f.DefValue {
	case "", "false", "0":
		return true
	}

	return false
}

// objectTableWords says the columns of the table of a workflow other than
// the leaf area, from folder.ObjectColumns.
func objectTableWords() string {
	var head, tail []string
	for _, column := range folder.ObjectColumns.Head {
		head = append(head, column.Name)
	}
	for _, column := range folder.ObjectColumns.Tail {
		tail = append(tail, column.Name)
	}

	return "a row an object of each photo measured, and a row for each photo not measured, with why. Its columns: " + strings.Join(head, ", ") +
		" (the object's type); then a column for each property of the workflow's object types that is a number, a boolean, a string or a list, its items joined by ;, " +
		"under the registry's own name (GET /v1/object-types), in its order; then " + strings.Join(tail, ", ") + ", as " + path.Join(folder.Out, folder.TableName) + " ends. Outlines and pictures are left out"
}
