package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

// Registry is the object-types registry (GET /v1/object-types): every
// object type a result can hold, with its properties, their types and
// their units.
type Registry struct {
	Version            int                           `json:"version"`
	StandardProperties []string                      `json:"standardProperties"`
	PropertyTemplates  map[string]PropertyDefinition `json:"propertyTemplates"`
	ObjectTypes        map[string]ObjectType         `json:"objectTypes"`
}

// ObjectType is what a result's object of the type holds.
type ObjectType struct {
	Label       string `json:"label"`
	PluralLabel string `json:"pluralLabel"`
	Description string `json:"description"`
	// IncludeProperties are properties it takes from the registry's
	// PropertyTemplates.
	IncludeProperties []string `json:"includeProperties"`
	// Properties are its own, in the registry's order.
	Properties Properties `json:"properties"`
}

// PropertyDefinition is a property of an object type, as far as the
// command line reads it.
type PropertyDefinition struct {
	Label string `json:"label"`
	// Type is the value's: number, integer, percentage, boolean, string,
	// the lists integer_list and string_list, a geometry_ type or a
	// media_ type.
	Type string `json:"type"`
	Unit string `json:"unit"`
	// ValueWords are each allowed value in a person's words, by value: a
	// reason to retake a photo, a warning or a verdict.
	ValueWords map[string]ValueWords `json:"valueWords,omitempty"`
}

// ValueWords say a property's value to a person: what it is, or what is
// wrong, and what to do about it.
type ValueWords struct {
	// Label is a sentence without its full stop.
	Label string `json:"label"`
	// Hint is one or two sentences with their full stops.
	Hint string `json:"hint,omitempty"`
}

// Property is a property of an object type, by its name.
type Property struct {
	Name string
	PropertyDefinition
}

// Properties are an object type's properties in the registry's order,
// which a JSON object read into a map would lose.
type Properties []Property

// UnmarshalJSON reads the properties of an object, in their order.
func (p *Properties) UnmarshalJSON(data []byte) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	open, err := decoder.Token()
	if err != nil {
		return err
	}
	if open == nil {
		*p = nil
		return nil
	}
	if open != json.Delim('{') {
		return fmt.Errorf("an object type's properties are %v, not an object", open)
	}
	var properties Properties
	for decoder.More() {
		key, err := decoder.Token()
		if err != nil {
			return err
		}
		var definition PropertyDefinition
		if err := decoder.Decode(&definition); err != nil {
			return err
		}
		properties = append(properties, Property{Name: key.(string), PropertyDefinition: definition})
	}
	if _, err := decoder.Token(); err != nil {
		return err
	}
	*p = properties

	return nil
}

// Tabled says a property's values go in a table's column: a number, a
// boolean, a string or a list of them. Geometry and pictures do not.
func (d PropertyDefinition) Tabled() bool {
	return !strings.HasPrefix(d.Type, "geometry_") && !strings.HasPrefix(d.Type, "media_")
}

// Columns are the names of the properties of the object types named
// that go in a table, in the registry's order: each type's own, then
// those it includes, each name once. A type the registry does not have
// adds none.
func (r Registry) Columns(types []string) []string {
	var names []string
	seen := map[string]bool{}
	add := func(name string, definition PropertyDefinition) {
		if definition.Tabled() && !seen[name] {
			seen[name] = true
			names = append(names, name)
		}
	}
	for _, name := range types {
		objectType, ok := r.ObjectTypes[name]
		if !ok {
			continue
		}
		for _, property := range objectType.Properties {
			add(property.Name, property.PropertyDefinition)
		}
		for _, included := range objectType.IncludeProperties {
			if definition, ok := r.PropertyTemplates[included]; ok {
				add(included, definition)
			}
		}
	}

	return names
}

// Label says n objects of a type, as the registry names them: "1 leaf",
// "3 leaves"; by the type's own name when the registry has none.
func (r Registry) Label(objectType string, n int) string {
	label := objectType
	if known, ok := r.ObjectTypes[objectType]; ok {
		switch {
		case n == 1 && known.Label != "":
			label = strings.ToLower(known.Label)
		case n != 1 && known.PluralLabel != "":
			label = strings.ToLower(known.PluralLabel)
		}
	}

	return fmt.Sprintf("%d %s", n, label)
}

// Words are a value of an object type's property in a person's words, as
// the registry says them; the value itself, as its label, when the
// registry has no words for it.
func (r Registry) Words(objectType, property, value string) ValueWords {
	for _, p := range r.ObjectTypes[objectType].Properties {
		if p.Name == property {
			if words, ok := p.ValueWords[value]; ok && words.Label != "" {
				return words
			}
		}
	}

	return ValueWords{Label: value}
}

// ObjectTypes reads the object-types registry.
func (c *Client) ObjectTypes(ctx context.Context) (Registry, error) {
	var registry Registry
	err := c.send(ctx, call{method: http.MethodGet, path: "/v1/object-types"}, &registry)

	return registry, err
}
