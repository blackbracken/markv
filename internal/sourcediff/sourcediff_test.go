package sourcediff

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
)

func TestFoldsLongUnchangedRuns(t *testing.T) {
	lines := make([]string, 30)
	for i := range lines {
		lines[i] = fmt.Sprintf("line %d", i)
	}
	changed := append([]string(nil), lines...)
	changed[20] = "line 20 changed"
	html := DiffHTML(strings.Join(lines, "\n")+"\n", strings.Join(changed, "\n")+"\n", 3)
	for _, pattern := range []string{`class="fold-ctl"`, `<tbody class="fold" hidden>`, `<span class="w-ins">.*changed</span>`} {
		if !regexp.MustCompile(pattern).MatchString(html) {
			t.Errorf("missing %s", pattern)
		}
	}
	// 折りたたまない指定
	if strings.Contains(DiffHTML(strings.Join(lines, "\n"), strings.Join(changed, "\n"), Unlimited), "fold") {
		t.Error("Unlimited must not fold")
	}
}

func TestNoDiff(t *testing.T) {
	if !strings.Contains(DiffHTML("a\n", "a\n", 3), "差分はありません") {
		t.Error("expected no-diff message")
	}
}

func TestViewHTML(t *testing.T) {
	got := ViewHTML("# a\r\n<b>\n")
	want := `<table class="sd sd-single"><colgroup><col class="c-no"><col class="c-code"></colgroup><tbody>` +
		`<tr><td class="no">1</td><td class="code"># a</td></tr><tr><td class="no">2</td><td class="code">&lt;b&gt;</td></tr></tbody></table>`
	if got != want {
		t.Errorf("\n got: %s\nwant: %s", got, want)
	}
	if !strings.Contains(ViewHTML(""), "内容がありません") {
		t.Error("expected empty message")
	}
}
