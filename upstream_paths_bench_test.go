package jsonschema

import "testing"

func BenchmarkAssertedFormats(b *testing.B) {
	for _, tc := range []struct {
		name  string
		value string
	}{
		{"email", "alex@[IPv6:2001:db8::1]"},
		{"idn-hostname", "bücher.example"},
		{"ipv4", "192.0.2.22"},
		{"time", "19:20:30+07:00"},
		{"uri", "https://alex@example.com:8443/path"},
	} {
		b.Run(tc.name, func(b *testing.B) {
			schema, err := NewCompiler().SetAssertFormat(true).Compile([]byte(`{"format":"` + tc.name + `"}`))
			if err != nil {
				b.Fatal(err)
			}

			for b.Loop() {
				if !schema.Validate(tc.value).IsValid() {
					b.Fatal("valid format rejected")
				}
			}
		})
	}
}

func BenchmarkValidatePointerDynamicRef(b *testing.B) {
	schema, err := NewCompiler().Compile([]byte(`{
		"$id":"https://example.com/root",
		"$ref":"other#/$defs/entry",
		"$defs":{"other":{"$id":"other","$defs":{
			"entry":{"type":"object","properties":{"name":{"$dynamicRef":"#name"}}},
			"name":{"$dynamicAnchor":"name","maxLength":16}
		}}}
	}`))
	if err != nil {
		b.Fatal(err)
	}

	input := map[string]any{"name": "hello"}
	for b.Loop() {
		if !schema.ValidateMap(input).IsValid() {
			b.Fatal("valid object rejected")
		}
	}
}
