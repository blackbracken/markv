package htmlutil

import (
	"strings"
	"testing"
)

func TestSafeURL(t *testing.T) {
	cases := []struct {
		url   string
		image bool
		want  string
		ok    bool
	}{
		{"javascript:alert(1)", false, "", false},
		{"JaVaScRiPt:alert(1)", false, "", false},
		{"java\tscript:alert(1)", false, "", false},
		{" javascript:alert(1)", false, "", false},
		{"data:text/html,x", false, "", false},
		{"https://example.com/a b", false, "https://example.com/a%20b", true},
		{"../docs/a.md#見出し", false, "../docs/a.md#見出し", true},
		{"mailto:a@example.com", false, "mailto:a@example.com", true},
		{"mailto:a@example.com", true, "", false},
	}
	for _, c := range cases {
		got, ok := SafeURL(c.url, c.image)
		if got != c.want || ok != c.ok {
			t.Errorf("SafeURL(%q, %v) = %q, %v; want %q, %v", c.url, c.image, got, ok, c.want, c.ok)
		}
	}
}

func TestJSONForScript(t *testing.T) {
	got, err := JSONForScript(map[string]string{"a": "</script>&  "})
	if err != nil {
		t.Fatal(err)
	}
	want := `{"a":"` + "\\u003c" + `/script>&` + "\\u2028\\u2029" + `"}`
	if got != want {
		t.Errorf("\n got: %s\nwant: %s", got, want)
	}
}

func TestScriptSafe(t *testing.T) {
	got := ScriptSafe(`a = "</script>"; b = "</SCRIPT >";`)
	if strings.Contains(strings.ToLower(got), "</script") {
		t.Errorf("not escaped: %s", got)
	}
}
