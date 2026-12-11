package apimodel

// Kind classifies a schema the way a command line needs to treat it.
type Kind int

// Schema kinds.
const (
	KindString Kind = iota
	KindInteger
	KindNumber
	KindBoolean
	KindList
	KindMap       // object with free keys and typed values
	KindStructure // object with declared properties
	KindDocument  // free-form JSON value
)

// Schema is the subset of an OpenAPI 2.0 schema the CLI relies on.
type Schema struct {
	Name        string // definition name, when the schema is a named definition
	Type        string
	Format      string
	Description string
	Properties  []*Property
	Items       *Schema
	// AdditionalProperties is the value schema of a map.
	AdditionalProperties *Schema
	Enum                 []string
	Default              any
	Example              any
	Minimum              *float64
	Maximum              *float64
	MinLength            *int
	MaxLength            *int
	Pattern              string
	Required             []string
	ReadOnly             bool
}

// Property is a named member of a structure, in declaration order.
type Property struct {
	Name   string
	Schema *Schema
}

// Kind returns how the schema is handled on the command line.
func (s *Schema) Kind() Kind {
	if s == nil {
		return KindDocument
	}
	switch s.Type {
	case "string":
		return KindString
	case "integer":
		return KindInteger
	case "number":
		return KindNumber
	case "boolean":
		return KindBoolean
	case "array":
		return KindList
	}
	switch {
	case len(s.Properties) > 0:
		return KindStructure
	case s.AdditionalProperties != nil:
		return KindMap
	}
	return KindDocument
}

// IsInt64String reports whether the schema is a 64-bit integer carried as a
// JSON string, as protobuf JSON mapping does.
func (s *Schema) IsInt64String() bool {
	return s != nil && s.Type == "string" && (s.Format == "int64" || s.Format == "uint64")
}

// Prop returns the schema of the named property, or nil.
func (s *Schema) Prop(name string) *Schema {
	if s == nil {
		return nil
	}
	for _, p := range s.Properties {
		if p.Name == name {
			return p.Schema
		}
	}
	return nil
}

// PropNames returns the property names in declaration order.
func (s *Schema) PropNames() []string {
	if s == nil {
		return nil
	}
	out := make([]string, len(s.Properties))
	for i, p := range s.Properties {
		out[i] = p.Name
	}
	return out
}

// IsRequired reports whether the named property is listed as required.
func (s *Schema) IsRequired(name string) bool {
	if s == nil {
		return false
	}
	for _, r := range s.Required {
		if r == name {
			return true
		}
	}
	return false
}

// TypeName returns the type label shown in help, using the vocabulary of the
// AWS CLI (string, integer, long, double, boolean, timestamp, list, map,
// structure, document).
func (s *Schema) TypeName() string {
	switch s.Kind() {
	case KindString:
		switch s.Format {
		case "date-time":
			return "timestamp"
		case "int64", "uint64":
			return "long"
		}
		return "string"
	case KindInteger:
		if s.Format == "int64" || s.Format == "uint64" {
			return "long"
		}
		return "integer"
	case KindNumber:
		return "double"
	case KindBoolean:
		return "boolean"
	case KindList:
		return "list"
	case KindMap:
		return "map"
	case KindStructure:
		return "structure"
	}
	return "document"
}
