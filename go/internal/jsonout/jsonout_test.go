package jsonout

import "testing"

func TestMarshal(t *testing.T) {
	got, err := Marshal(map[string]any{"b": "Tours & Travel <x>", "a": []int{1}})
	if err != nil {
		t.Fatal(err)
	}
	want := "{\n  \"a\": [\n    1\n  ],\n  \"b\": \"Tours & Travel <x>\"\n}\n"
	if string(got) != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
