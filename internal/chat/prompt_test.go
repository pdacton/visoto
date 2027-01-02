package chat

import "testing"

func TestTransformIRIsToLinks(t *testing.T) {
	const a, b = "[a](/resource?iri=https%3A%2F%2Fex.test%2Fa)", "[b](/resource?iri=https%3A%2F%2Fex.test%2Fb)"
	for in, want := range map[string]string{
		"https://ex.test/a":                      a,
		"See https://ex.test/a.":                 "See " + a + ".",
		"Is it https://ex.test/a?":               "Is it " + a + "?",
		"https://ex.test/a, then more":           a + ", then more",
		"Look: https://ex.test/a...\nNext":       "Look: " + a + "...\nNext",
		"https://ex.test/a https://ex.test/b":    a + " " + b,
		"https://ex.test/v1.2 is":                "[v1.2](/resource?iri=https%3A%2F%2Fex.test%2Fv1.2) is",
		"(https://ex.test/a)":                    "(https://ex.test/a)",
		"See [a](https://ex.test/a).":            "See " + a + ".",
		"[https://ex.test/a](https://ex.test/a)": "[https://ex.test/a](/resource?iri=https%3A%2F%2Fex.test%2Fa)",
	} {
		if got := transformIRIsToLinks(in); got != want {
			t.Errorf("%q\n got %q\nwant %q", in, got, want)
		}
	}
}
