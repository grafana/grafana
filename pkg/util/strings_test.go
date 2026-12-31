package util

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
)

func TestStringsFallback2(t *testing.T) {
	tests := []struct {
		val1     string
		val2     string
		expected string
	}{
		// testing every scenario
		{"", "", ""},
		{"1", "", "1"},
		{"1", "2", "1"},
		{"", "2", "2"},
	}
	for _, testcase := range tests {
		assert.EqualValues(t, testcase.expected, StringsFallback2(testcase.val1, testcase.val2))
	}
}

func TestStringsFallback3(t *testing.T) {
	tests := []struct {
		val1     string
		val2     string
		val3     string
		expected string
	}{
		{"", "", "", ""},
		{"1", "", "", "1"},
		{"1", "2", "", "1"},
		{"1", "2", "3", "1"},
		{"", "2", "", "2"},
		{"", "2", "3", "2"},
		{"", "", "3", "3"},
	}
	for _, testcase := range tests {
		assert.EqualValues(t, testcase.expected, StringsFallback3(testcase.val1, testcase.val2, testcase.val3))
	}
}

func TestSplitString(t *testing.T) {
	tests := map[string][]string{
		"":                       {},
		"test":                   {"test"},
		"  test1 test2 test3":    {"test1", "test2", "test3"},
		"test1,test2,test3":      {"test1", "test2", "test3"},
		"test1, test2, test3":    {"test1", "test2", "test3"},
		"test1 , test2 test3":    {"test1", "test2", "test3"},
		"foo, bar baz":           {"foo", "bar", "baz"},
		`["foo", "bar baz"]`:     {"foo", "bar baz"},
		`["foo", "bar \"baz\""]`: {"foo", "bar \"baz\""},
		` ["foo", "bar baz"]`:    {"foo", "bar baz"},
		`"foo", "bar", "baz"`:    {"foo", "bar", "baz"},
		`"foo" "bar" "baz"`:      {"foo", "bar", "baz"},
		` "foo" "bar" "baz"  `:   {"foo", "bar", "baz"},
		`"foo", "bar baz"`:       {"foo", "bar baz"},
		`"foo", bar "baz"`:       {"foo", "bar", "baz"},
		`"first string", "second string", "third string"`:               {"first string", "second string", "third string"},
		`"first string" "second string" "third string" "fourth string"`: {"first string", "second string", "third string", "fourth string"},
		`[]`: {},
	}
	for input, expected := range tests {
		assert.EqualValues(t, expected, SplitString(input))
	}
}

func BenchmarkSplitString(b *testing.B) {
	b.Run("empty input", func(b *testing.B) {
		for range b.N {
			SplitString("")
		}
	})
	b.Run("single string", func(b *testing.B) {
		for range b.N {
			SplitString("test")
		}
	})
	b.Run("space-separated", func(b *testing.B) {
		for range b.N {
			SplitString("test1 test2 test3")
		}
	})
	b.Run("comma-separated", func(b *testing.B) {
		for range b.N {
			SplitString("test1,test2,test3")
		}
	})
	b.Run("comma-separated with spaces", func(b *testing.B) {
		for range b.N {
			SplitString("test1 , test2 test3")
		}
	})
	b.Run("mixed commas and spaces", func(b *testing.B) {
		for range b.N {
			SplitString("test1 , test2 test3,test4")
		}
	})
	b.Run("very long mixed", func(b *testing.B) {
		for range b.N {
			SplitString("test1 , test2 test3,test4, test5 test6 test7,test8 test9 test10" +
				" test11 test12 test13,test14 test15 test16,test17 test18 test19,test20 test21 test22" +
				" test23,test24 test25 test26,test27 test28 test29,test30 test31 test32" +
				" test33,test34 test35 test36,test37 test38 test39,test40 test41 test42" +
				" test43,test44 test45 test46,test47 test48 test49,test50 test51 test52" +
				" test53,test54 test55 test56,test57 test58 test59,test60 test61 test62" +
				" test63,test64 test65 test66,test67 test68 test69,test70 test71 test72" +
				" test73,test74 test75 test76,test77 test78 test79,test80 test81 test82" +
				" test83,test84 test85 test86,test87 test88 test89,test90 test91 test92" +
				" test93,test94 test95 test96,test97 test98 test99,test100 ")
		}
	})
}

func TestDateAge(t *testing.T) {
	assert.Equal(t, "?", GetAgeString(time.Time{})) // base case

	tests := map[time.Duration]string{
		-1 * time.Hour:       "< 1 minute", // one hour in the future
		0:                    "< 1 minute",
		2 * time.Second:      "< 1 minute",
		2 * time.Minute:      "2 minutes",
		2 * time.Hour:        "2 hours",
		3 * 24 * time.Hour:   "3 days",
		67 * 24 * time.Hour:  "2 months",
		409 * 24 * time.Hour: "1 year",
	}
	for elapsed, expected := range tests {
		assert.Equalf(
			t,
			expected,
			GetAgeString(time.Now().Add(-elapsed)),
			"duration '%s'",
			elapsed.String(),
		)
	}
}

func TestToCamelCase(t *testing.T) {
	tests := map[string]string{
		"kebab-case-string": "kebabCaseString",
		"snake_case_string": "snakeCaseString",
		"mixed-case_string": "mixedCaseString",
		"alreadyCamelCase":  "alreadyCamelCase",
		"":                  "",
	}
	for input, expected := range tests {
		assert.Equal(t, expected, ToCamelCase(input))
	}
}

func TestCapitalize(t *testing.T) {
	tests := map[string]string{
		"properly capitalizes": "Properly capitalizes",
		"Already capitalized":  "Already capitalized",
		"":                     "",
	}
	for input, expected := range tests {
		assert.Equal(t, expected, Capitalize(input))
	}
}

func TestStripBOM(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{
			name:  "string with BOM at start",
			input: "\ufeffHello World",
			want:  "Hello World",
		},
		{
			name:  "string with BOM in middle",
			input: "Hello\ufeffWorld",
			want:  "HelloWorld",
		},
		{
			name:  "string with multiple BOMs",
			input: "\ufeffHello\ufeffWorld\ufeff",
			want:  "HelloWorld",
		},
		{
			name:  "string without BOM",
			input: "Hello World",
			want:  "Hello World",
		},
		{
			name:  "empty string",
			input: "",
			want:  "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := StripBOM(tt.input)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestStripBOMFromBytes(t *testing.T) {
	tests := []struct {
		name  string
		input []byte
		want  []byte
	}{
		{
			name:  "bytes with UTF-8 BOM prefix",
			input: []byte{0xEF, 0xBB, 0xBF, 'H', 'e', 'l', 'l', 'o'},
			want:  []byte("Hello"),
		},
		{
			name:  "bytes with Unicode BOM character in string",
			input: []byte("\ufeffHello"),
			want:  []byte("Hello"),
		},
		{
			name:  "bytes with both UTF-8 BOM and Unicode BOM",
			input: []byte{0xEF, 0xBB, 0xBF, 0xEF, 0xBB, 0xBF, 'H', 'e', 'l', 'l', 'o'},
			want:  []byte("Hello"),
		},
		{
			name:  "bytes without BOM",
			input: []byte("Hello"),
			want:  []byte("Hello"),
		},
		{
			name:  "empty bytes",
			input: []byte{},
			want:  []byte(""),
		},
		{
			name:  "incomplete UTF-8 BOM",
			input: []byte{0xEF, 0xBB, 'H'},
			want:  []byte{0xEF, 0xBB, 'H'},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := StripBOMFromBytes(tt.input)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestStripBOMFromInterface(t *testing.T) {
	tests := []struct {
		name  string
		input any
		want  any
	}{
		{
			name:  "simple string with BOM",
			input: "\ufeffHello",
			want:  "Hello",
		},
		{
			name: "map with BOM in string values",
			input: map[string]any{
				"key1": "\ufeffvalue1",
				"key2": "value2",
			},
			want: map[string]any{
				"key1": "value1",
				"key2": "value2",
			},
		},
		{
			name: "nested map with BOMs",
			input: map[string]any{
				"outer": map[string]any{
					"inner": "\ufeffvalue",
				},
			},
			want: map[string]any{
				"outer": map[string]any{
					"inner": "value",
				},
			},
		},
		{
			name: "slice with BOM in string elements",
			input: []any{
				"\ufeffitem1",
				"item2",
				"\ufeffitem3",
			},
			want: []any{
				"item1",
				"item2",
				"item3",
			},
		},
		{
			name: "complex nested structure",
			input: map[string]any{
				"title": "\ufeffDashboard",
				"panels": []any{
					map[string]any{
						"type":  "\ufeffgraph",
						"title": "\ufeffPanel 1",
					},
					map[string]any{
						"type":  "table",
						"title": "\ufeffPanel 2",
					},
				},
			},
			want: map[string]any{
				"title": "Dashboard",
				"panels": []any{
					map[string]any{
						"type":  "graph",
						"title": "Panel 1",
					},
					map[string]any{
						"type":  "table",
						"title": "Panel 2",
					},
				},
			},
		},
		{
			name:  "non-string type (int)",
			input: 42,
			want:  42,
		},
		{
			name:  "non-string type (bool)",
			input: true,
			want:  true,
		},
		{
			name:  "nil value",
			input: nil,
			want:  nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := StripBOMFromInterface(tt.input)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestTruncateUTF8(t *testing.T) {
	tests := []struct {
		name     string
		s        string
		n        int
		expected string
	}{
		{name: "shorter than n is untouched", s: "hello", n: 10, expected: "hello"},
		{name: "exactly n is untouched", s: "hello", n: 5, expected: "hello"},
		{name: "ascii is truncated to n bytes", s: "hello world", n: 5, expected: "hello"},
		{name: "does not split a multi-byte rune", s: "héllo", n: 2, expected: "h"}, // 'é' is 2 bytes, byte 2 is mid-rune
		{name: "n=0 returns empty string", s: "hello", n: 0, expected: ""},
		{name: "negative n returns empty string instead of panicking", s: "hello", n: -1, expected: ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			result := TruncateUTF8(tc.s, tc.n)
			assert.Equal(t, tc.expected, result)
			if tc.n >= 0 {
				assert.LessOrEqual(t, len(result), tc.n)
			}
			assert.True(t, utf8.ValidString(result))
		})
	}
}

func TestSanitizeControlChars(t *testing.T) {
	tests := []struct {
		name     string
		s        string
		maxBytes int
		expected string
	}{
		{name: "plain value passes through unchanged", s: "hello-world", maxBytes: 128, expected: "hello-world"},
		{name: "CRLF is stripped", s: "foo\r\nbar", maxBytes: 128, expected: "foobar"},
		{name: "other ASCII control characters are stripped", s: "foo\x00\x01\x1f\x7fbar", maxBytes: 128, expected: "foobar"},
		{name: "C1 control characters are stripped too", s: "foo\u0085\u009fbar", maxBytes: 128, expected: "foobar"}, // unicode.IsControl covers 0x80-0x9F, not just ASCII
		{name: "unicode passes through unchanged", s: "plugin/grafana-slo-app 日本語 😀", maxBytes: 128, expected: "plugin/grafana-slo-app 日本語 😀"},
		{name: "result is truncated after stripping, without splitting a multi-byte rune", s: strings.Repeat("a", 3) + "é", maxBytes: 3, expected: "aaa"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			result := SanitizeControlChars(tc.s, tc.maxBytes)
			assert.Equal(t, tc.expected, result)
			assert.True(t, utf8.ValidString(result))
		})
	}
}

func TestStripBOMFromStruct(t *testing.T) {
	type SimpleStruct struct {
		Title       string
		Description string
	}

	type NestedStruct struct {
		Name  string
		Inner SimpleStruct
	}

	type ComplexStruct struct {
		Title       string
		Description *string
		Tags        []string
		Metadata    map[string]string
		Nested      *NestedStruct
	}

	type Holder struct {
		Value any
	}

	type namedString string

	type Element struct {
		Title   string
		Options any
	}

	type NestedValues struct {
		Elements map[string]Element
		Values   map[string]any
		Named    map[string]namedString
		Nil      any
	}

	tests := []struct {
		name  string
		input any
		check func(t *testing.T, input any)
	}{
		{
			name: "simple struct with BOMs",
			input: &SimpleStruct{
				Title:       "\ufeffHello",
				Description: "World\ufeff",
			},
			check: func(t *testing.T, input any) {
				s := input.(*SimpleStruct)
				assert.Equal(t, "Hello", s.Title)
				assert.Equal(t, "World", s.Description)
			},
		},
		{
			name: "struct with pointer string fields",
			input: &ComplexStruct{
				Title:       "\ufeffTitle",
				Description: new("Description\ufeff"),
			},
			check: func(t *testing.T, input any) {
				s := input.(*ComplexStruct)
				assert.Equal(t, "Title", s.Title)
				assert.NotNil(t, s.Description)
				assert.Equal(t, "Description", *s.Description)
			},
		},
		{
			name: "struct with nil pointer string",
			input: &ComplexStruct{
				Title:       "\ufeffTitle",
				Description: nil,
			},
			check: func(t *testing.T, input any) {
				s := input.(*ComplexStruct)
				assert.Equal(t, "Title", s.Title)
				assert.Nil(t, s.Description)
			},
		},
		{
			name: "struct with string slice",
			input: &ComplexStruct{
				Title: "\ufeffTitle",
				Tags:  []string{"\ufefftag1", "tag2\ufeff", "\ufefftag3\ufeff"},
			},
			check: func(t *testing.T, input any) {
				s := input.(*ComplexStruct)
				assert.Equal(t, "Title", s.Title)
				assert.Equal(t, []string{"tag1", "tag2", "tag3"}, s.Tags)
			},
		},
		{
			name: "struct with map",
			input: &ComplexStruct{
				Title: "\ufeffTitle",
				Metadata: map[string]string{
					"key1": "\ufeffvalue1",
					"key2": "value2\ufeff",
				},
			},
			check: func(t *testing.T, input any) {
				s := input.(*ComplexStruct)
				assert.Equal(t, "Title", s.Title)
				assert.Equal(t, "value1", s.Metadata["key1"])
				assert.Equal(t, "value2", s.Metadata["key2"])
			},
		},
		{
			name: "nested struct",
			input: &NestedStruct{
				Name: "\ufeffOuter",
				Inner: SimpleStruct{
					Title:       "\ufeffInner Title",
					Description: "Inner Description\ufeff",
				},
			},
			check: func(t *testing.T, input any) {
				s := input.(*NestedStruct)
				assert.Equal(t, "Outer", s.Name)
				assert.Equal(t, "Inner Title", s.Inner.Title)
				assert.Equal(t, "Inner Description", s.Inner.Description)
			},
		},
		{
			name: "complex nested structure",
			input: &ComplexStruct{
				Title:       "\ufeffMain Title",
				Description: new("Main Description\ufeff"),
				Tags:        []string{"\ufefftag1", "tag2\ufeff"},
				Metadata: map[string]string{
					"author": "\ufeffJohn Doe",
				},
				Nested: &NestedStruct{
					Name: "\ufeffNested",
					Inner: SimpleStruct{
						Title:       "\ufeffNested Inner",
						Description: "Description\ufeff",
					},
				},
			},
			check: func(t *testing.T, input any) {
				s := input.(*ComplexStruct)
				assert.Equal(t, "Main Title", s.Title)
				assert.Equal(t, "Main Description", *s.Description)
				assert.Equal(t, []string{"tag1", "tag2"}, s.Tags)
				assert.Equal(t, "John Doe", s.Metadata["author"])
				assert.NotNil(t, s.Nested)
				assert.Equal(t, "Nested", s.Nested.Name)
				assert.Equal(t, "Nested Inner", s.Nested.Inner.Title)
				assert.Equal(t, "Description", s.Nested.Inner.Description)
			},
		},
		{
			name: "nested map and interface values",
			input: &NestedValues{
				Elements: map[string]Element{
					"panel": {
						Title: "\ufefftitle",
						Options: map[string]any{
							"text": "value\ufeff",
							"list": []any{"\ufeffitem", nil},
						},
					},
				},
				Values: map[string]any{"nested": map[string]any{"value": "\ufefftext"}, "number": 42},
				Named:  map[string]namedString{"key": "\ufeffnamed"},
			},
			check: func(t *testing.T, input any) {
				assert.Equal(t, &NestedValues{
					Elements: map[string]Element{
						"panel": {
							Title: "title",
							Options: map[string]any{
								"text": "value",
								"list": []any{"item", nil},
							},
						},
					},
					Values: map[string]any{"nested": map[string]any{"value": "text"}, "number": 42},
					Named:  map[string]namedString{"key": "named"},
				}, input)
			},
		},
		{
			name:  "interface holding struct value",
			input: &Holder{Value: SimpleStruct{Title: "\ufeffHello"}},
			check: func(t *testing.T, input any) {
				assert.Equal(t, SimpleStruct{Title: "Hello"}, input.(*Holder).Value)
			},
		},
		{
			name:  "interface holding struct pointer",
			input: &Holder{Value: &SimpleStruct{Title: "\ufeffHello"}},
			check: func(t *testing.T, input any) {
				assert.Equal(t, &SimpleStruct{Title: "Hello"}, input.(*Holder).Value)
			},
		},
		{
			name: "struct without BOMs",
			input: &SimpleStruct{
				Title:       "Clean Title",
				Description: "Clean Description",
			},
			check: func(t *testing.T, input any) {
				s := input.(*SimpleStruct)
				assert.Equal(t, "Clean Title", s.Title)
				assert.Equal(t, "Clean Description", s.Description)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			StripBOMFromStruct(tt.input)
			tt.check(t, tt.input)
		})
	}
}

// Benchmark StripBOMFromStruct performance
func BenchmarkStripBOMFromStruct(b *testing.B) {
	type SmallStruct struct {
		Title       string
		Description string
	}

	type MediumStruct struct {
		Title       string
		Description *string
		Tags        []string
		Metadata    map[string]string
	}

	type LargeStruct struct {
		Title       string
		Description *string
		Tags        []string
		Categories  []string
		Metadata    map[string]string
		Properties  map[string]string
		Nested      *MediumStruct
	}

	b.Run("small struct", func(b *testing.B) {
		s := &SmallStruct{
			Title:       "\ufeffTitle",
			Description: "Description\ufeff",
		}
		b.ResetTimer()
		for range b.N {
			StripBOMFromStruct(s)
		}
	})

	b.Run("medium struct", func(b *testing.B) {
		s := &MediumStruct{
			Title:       "\ufeffTitle",
			Description: new("Description\ufeff"),
			Tags:        []string{"\ufefftag1", "tag2\ufeff", "tag3"},
			Metadata: map[string]string{
				"key1": "\ufeffvalue1",
				"key2": "value2\ufeff",
			},
		}
		b.ResetTimer()
		for range b.N {
			StripBOMFromStruct(s)
		}
	})

	b.Run("large nested struct", func(b *testing.B) {
		s := &LargeStruct{
			Title:       "\ufeffTitle",
			Description: new("Description\ufeff"),
			Tags:        []string{"\ufefftag1", "tag2\ufeff", "tag3", "tag4", "tag5"},
			Categories:  []string{"\ufeffcat1", "cat2\ufeff", "cat3", "cat4"},
			Metadata: map[string]string{
				"author": "\ufeffJohn Doe",
				"status": "published\ufeff",
			},
			Properties: map[string]string{
				"color": "\ufeffblue",
				"size":  "large\ufeff",
			},
			Nested: &MediumStruct{
				Title:       "\ufeffNested Title",
				Description: new("Nested Description\ufeff"),
				Tags:        []string{"\ufefftag1", "tag2\ufeff"},
				Metadata: map[string]string{
					"nested": "\ufeffvalue",
				},
			},
		}
		b.ResetTimer()
		for range b.N {
			StripBOMFromStruct(s)
		}
	})
}
