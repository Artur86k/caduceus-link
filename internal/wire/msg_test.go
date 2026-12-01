package wire

import (
	"strings"
	"testing"
)

// A code keeps its meaning when a keyboard capitalises its first letter or a text field breaks it
// into lines, and anything else is still refused.
func TestCodesSurviveTypingAndPasting(t *testing.T) {
	link := PairLink{Addr: "relay.example:47900", RelayKey: "rk", AgentKey: "ak", Secret: "s3cret", Name: "home-pc"}
	code := link.String()
	half := len(code) / 2
	for name, typed := range map[string]string{
		"as it is":          code,
		"capital letter":    "C" + code[1:],
		"spaces around":     "  " + code + "\n",
		"broken into lines": code[:half] + "\n" + code[half:],
	} {
		got, err := ParsePairLink(typed)
		if err != nil || got != link {
			t.Fatalf("%s: %+v, %v", name, got, err)
		}
	}
	for name, typed := range map[string]string{
		"empty":            "",
		"another kind":     strings.Replace(code, "cad-pair:", "cad-relay:", 1),
		"damaged":          code[:len(code)-3] + "!!!",
		"only the heading": "cad-pair:",
	} {
		if _, err := ParsePairLink(typed); err == nil {
			t.Fatalf("%s was taken for a pairing code", name)
		}
	}
}
