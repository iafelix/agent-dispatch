package diff

import (
	"errors"
	"strings"
	"testing"
)

func render(ops []Op) string {
	var b strings.Builder
	for _, o := range ops {
		switch o.Kind {
		case Add:
			b.WriteString("+")
		case Del:
			b.WriteString("-")
		case Equal:
			b.WriteString(" ")
		}
		b.WriteString(o.Text + "\n")
	}
	return b.String()
}

func TestLines(t *testing.T) {
	for name, c := range map[string]struct{ a, b, want string }{
		"identical":           {"a\nb", "a\nb", " a\n b\n"},
		"line added":          {"a\nc", "a\nb\nc", " a\n+b\n c\n"},
		"line removed":        {"a\nb\nc", "a\nc", " a\n-b\n c\n"},
		"line replaced":       {"a\nb\nc", "a\nx\nc", " a\n-b\n+x\n c\n"},
		"everything new":      {"", "a\nb", "+a\n+b\n"},
		"everything gone":     {"a\nb", "", "-a\n-b\n"},
		"both empty":          {"", "", ""},
		"completely replaced": {"a", "b", "-a\n+b\n"},
		"tail grows":          {"a", "a\nb\nc", " a\n+b\n+c\n"},
		"tail shrinks":        {"a\nb\nc", "a", " a\n-b\n-c\n"},
		"head grows":          {"c", "a\nb\nc", "+a\n+b\n c\n"},
		"blank lines count":   {"a\n\nb", "a\nb", " a\n-\n b\n"},
	} {
		got, err := Lines(c.a, c.b)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if render(got) != c.want {
			t.Errorf("%s:\n got %q\nwant %q", name, render(got), c.want)
		}
	}
}

func TestCountsSummarizeTheChange(t *testing.T) {
	ops, _ := Lines("a\nb\nc", "a\nx\ny\nc")
	added, removed := Counts(ops)
	if added != 2 || removed != 1 {
		t.Fatalf("added = %d, removed = %d", added, removed)
	}
}

func TestLinesRefusesInputsTooLargeToDiff(t *testing.T) {
	big := strings.Repeat("line\n", MaxLines+1)
	if _, err := Lines(big, "x"); !errors.Is(err, ErrTooLarge) {
		t.Errorf("large old text: %v", err)
	}
	if _, err := Lines("x", big); !errors.Is(err, ErrTooLarge) {
		t.Errorf("large new text: %v", err)
	}
	if _, err := Lines(strings.Repeat("line\n", MaxLines-1), strings.Repeat("line\n", MaxLines-1)); err != nil {
		t.Errorf("a text at the limit must work: %v", err)
	}
}
