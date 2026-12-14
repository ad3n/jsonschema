package jsonschema

import "testing"

func FuzzValidateRecursiveStruct(f *testing.F) {
	schema, err := NewCompiler().Compile([]byte(`{"$ref":"#","type":"object"}`))
	if err != nil {
		f.Fatal(err)
	}

	f.Add([]byte("input"))
	f.Fuzz(func(t *testing.T, payload []byte) {
		input := struct{ Payload any }{Payload: payload}
		if !schema.ValidateStruct(input).IsValid() {
			t.Fatal("valid object rejected by recursive schema")
		}
	})
}

func TestConcurrentEmbeddedStructAccess(t *testing.T) {
	type Contact struct {
		Email string `json:"email"`
	}

	type record struct {
		*Contact
	}

	schema, err := NewCompiler().Compile([]byte(`{
		"type":"object",
		"required":["email"],
		"properties":{"email":{"default":"alex@example.com"}}
	}`))
	if err != nil {
		t.Fatal(err)
	}

	input := []byte(`{}`)
	for range 16 {
		t.Run("record", func(t *testing.T) {
			t.Parallel()

			var destination record
			if err := schema.Unmarshal(&destination, input); err != nil {
				t.Fatal(err)
			}

			if destination.Contact == nil || destination.Email != "alex@example.com" {
				t.Fatal("default did not populate the embedded field")
			}

			if !schema.ValidateStruct(destination).IsValid() {
				t.Fatal("validation did not see the embedded field")
			}

			destination.Email = "updated@example.com"
			var another record
			if err := schema.Unmarshal(&another, input); err != nil {
				t.Fatal(err)
			}

			if another.Contact == nil || another.Contact == destination.Contact || another.Email != "alex@example.com" {
				t.Fatal("unmarshal destinations share embedded state")
			}
		})
	}
}
