package jsonschema

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSchemaIsValidMatchesValidation(t *testing.T) {
	type jsonBytes []byte
	type record struct {
		Name string `json:"name"`
	}

	compiler := NewCompiler().SetAssertFormat(true).RegisterFormat("custom", func(value any) bool {
		return value == "allowed"
	}, "string")
	schema, err := compiler.Compile([]byte(`{
		"type":"object",
		"required":["name"],
		"properties":{"name":{"format":"custom"}},
		"unevaluatedProperties":false
	}`))
	require.NoError(t, err)

	inputs := []struct {
		instance any
		valid    bool
	}{
		{map[string]any{"name": "allowed"}, true},
		{record{Name: "allowed"}, true},
		{jsonBytes(`{"name":"allowed"}`), true},
		{[]byte(`{"name":"unallowed"}`), false},
		{[]byte(`{"name":`), false},
		{map[string]any{"name": "allowed", "extra": true}, false},
		{nil, false},
	}

	for _, input := range inputs {
		require.Equal(t, input.valid, schema.IsValid(input.instance))
		require.Equal(t, input.valid, schema.Validate(input.instance).IsValid())
	}

	compiler.WithDecoderJSON(func(_ []byte, dst any) error {
		*dst.(*any) = map[string]any{"name": "allowed"}
		return nil
	})
	require.True(t, schema.IsValid(jsonBytes("custom input")))
	require.True(t, schema.Validate(jsonBytes("custom input")).IsValid())

	var nilSchema *Schema
	require.False(t, nilSchema.IsValid(nil))
	builder := String()
	require.True(t, builder.IsValid("allowed"))
	builder.Ref = "#/$defs/missing"
	require.False(t, builder.IsValid("allowed"))
}

func TestPooledRootAnnotationsAreRequestLocal(t *testing.T) {
	tests := []struct {
		name    string
		permit  string
		reject  string
		input   any
		keyword string
	}{
		{"object", `{"properties":{"name":true}}`, `{"unevaluatedProperties":false}`, map[string]any{"name": "value"}, "properties"},
		{"array", `{"prefixItems":[true]}`, `{"unevaluatedItems":false}`, []any{"value"}, "unevaluatedItems"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			permissive, err := NewCompiler().Compile([]byte(tc.permit))
			require.NoError(t, err)
			restrictive, err := NewCompiler().Compile([]byte(tc.reject))
			require.NoError(t, err)

			for range 8 {
				t.Run("shared schema", func(t *testing.T) {
					t.Parallel()
					first := restrictive.Validate(tc.input)
					require.False(t, first.IsValid())
					first.AddAnnotation("caller", "owned")

					for range 64 {
						require.True(t, permissive.IsValid(tc.input))
						require.False(t, restrictive.IsValid(tc.input))
						require.True(t, permissive.Validate(tc.input).IsValid())
						current := restrictive.Validate(tc.input)
						require.False(t, current.IsValid())
						require.NotContains(t, current.Annotations, "caller")

						current.SetInvalid().AddAnnotation("caller", "another result")
					}

					require.False(t, first.IsValid())
					require.Equal(t, "owned", first.Annotations["caller"])
					require.Contains(t, first.Errors, tc.keyword)
				})
			}
		})
	}
}
