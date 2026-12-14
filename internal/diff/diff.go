// Package diff compares two texts line by line.
package diff

import (
	"errors"
	"strings"
)

// MaxLines is the most lines either text may have. The comparison needs memory
// proportional to the product of the two lengths, so larger inputs are refused.
const MaxLines = 2000

// ErrTooLarge is returned when a text has more than MaxLines lines.
var ErrTooLarge = errors.New("diff: text is too large to compare")

// Kind says what happened to a line.
type Kind string

// Line kinds.
const (
	Equal Kind = "equal"
	Add   Kind = "add"
	Del   Kind = "del"
)

// Op is one line of the result, in order.
type Op struct {
	Kind Kind   `json:"kind"`
	Text string `json:"text"`
}

// Lines compares two texts and returns every line of both, marked as equal, added or removed.
func Lines(oldText, newText string) ([]Op, error) {
	a, b := split(oldText), split(newText)
	if len(a) > MaxLines || len(b) > MaxLines {
		return nil, ErrTooLarge
	}
	width := len(b) + 1
	// lcs[i*width+j] is the length of the longest common subsequence of a[i:] and b[j:].
	lcs := make([]uint16, (len(a)+1)*width)
	for i := len(a) - 1; i >= 0; i-- {
		for j := len(b) - 1; j >= 0; j-- {
			if a[i] == b[j] {
				lcs[i*width+j] = lcs[(i+1)*width+j+1] + 1
			} else {
				lcs[i*width+j] = max(lcs[(i+1)*width+j], lcs[i*width+j+1])
			}
		}
	}
	var ops []Op
	i, j := 0, 0
	for i < len(a) && j < len(b) {
		switch {
		case a[i] == b[j]:
			ops = append(ops, Op{Equal, a[i]})
			i++
			j++
		case lcs[(i+1)*width+j] >= lcs[i*width+j+1]:
			ops = append(ops, Op{Del, a[i]})
			i++
		default:
			ops = append(ops, Op{Add, b[j]})
			j++
		}
	}
	for ; i < len(a); i++ {
		ops = append(ops, Op{Del, a[i]})
	}
	for ; j < len(b); j++ {
		ops = append(ops, Op{Add, b[j]})
	}
	return ops, nil
}

// Counts returns how many lines were added and removed.
func Counts(ops []Op) (added, removed int) {
	for _, o := range ops {
		switch o.Kind {
		case Add:
			added++
		case Del:
			removed++
		case Equal:
		}
	}
	return added, removed
}

func split(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}
