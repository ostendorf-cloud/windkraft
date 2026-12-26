// SPDX-License-Identifier: Elastic-2.0

package secrets

import (
	"encoding/json"
	"maps"
	"strings"
	"testing"
)

// Every fixture is built from two parts, so this file never holds what the push
// check of the runner refuses.
func fill(n int) string { return strings.Repeat("aB3dE6gH9j", n/10+1)[:n] }

var pemBody = fill(64) + "\n" + fill(64) + "\n" + fill(20) + "=="

func pem(body string) string {
	return "-----BEGIN OPENSSH " + "PRIVATE KEY-----\n" + body + "\n-----END OPENSSH " + "PRIVATE KEY-----"
}

var samples = map[string]string{
	"GitHub token":         "ghp_" + fill(36),
	"windkraft token":      "wkt_" + fill(43),
	"Anthropic key":        "sk-ant-" + "api03-" + fill(95),
	"OpenAI key":           "sk-proj-" + fill(120),
	"Google API key":       "AIza" + fill(35),
	"Google client secret": "GOCSPX-" + fill(28),
	"GitLab token":         "glpat-" + fill(20),
	"npm token":            "npm_" + fill(36),
	"Slack token":          "xoxb-" + "1234567890-1234567890-" + fill(24),
	"private key":          pem(pemBody),
}

func TestPatterns(t *testing.T) {
	t.Parallel()
	more := []string{
		"gho_" + fill(36), "ghu_" + fill(36), "ghs_" + fill(36), "ghr_" + fill(36), "github_pat_" + fill(22) + "_" + fill(59),
		"ghs_" + "123456_eyJ" + fill(30) + "." + fill(40) + "." + fill(40), "wkr_" + fill(43), "wkp_" + fill(43), "wke_" + fill(43), "wkh_" + fill(43), "wku_" + fill(43), "sk-" + fill(48),
	}
	for _, v := range more {
		out, found := NewSet(nil).Redact("a " + v + " b")
		if len(found) != 1 || strings.Contains(out, v[8:]) {
			t.Errorf("%q: %q %v", v[:6], out, found)
		}
	}
	for kind, v := range samples {
		out, found := NewSet(nil).Redact("before " + v + " after")
		want := "before [secret removed: " + kind + "] after"
		if out != want || len(found) != 1 || found[0] != (Match{Source: Pattern, Name: kind}) {
			t.Errorf("%s: %q %v", kind, out, found)
		}
	}
}

func TestNearMisses(t *testing.T) {
	t.Parallel()
	for name, text := range map[string]string{
		"short GitHub":          "ghp_" + fill(35),
		"short windkraft":       "wkt_" + fill(42),
		"long windkraft":        "wkt_" + fill(44),
		"long npm":              "npm_" + fill(37),
		"short Anthropic":       "sk-ant-" + "api03-" + fill(20),
		"a word with sk-":       "task-" + fill(30),
		"a prefix alone":        "ghp_ and github_pat_ and AIza",
		"an example key":        pem("..."),
		"a public key":          "-----BEGIN PUBLIC KEY-----\n" + pemBody + "\n-----END PUBLIC KEY-----",
		"a header in the prose": "a block begins with -----BEGIN " + "PRIVATE KEY----- and ends later.",
	} {
		if out, found := NewSet(nil).Redact(text); out != text || len(found) != 0 {
			t.Errorf("%s: %q %v", name, out, found)
		}
	}
}

func TestKnownValues(t *testing.T) {
	t.Parallel()
	set := NewSet([]Known{
		{Value: "ghp_" + fill(36), Source: Variable, Name: "GH_TOKEN"},
		{Value: "ghp_" + fill(36), Source: GitHubLogin},
		{Value: "short", Source: Variable, Name: "A_KEY"},
		{Value: "/etc/keys/deploy-key-file", Source: Variable, Name: "B_KEY"},
		{Value: "p4ss\"word\\value<>", Source: Variable, Name: "DB_PASSWORD"},
	})
	out, found := set.Redact("short /etc/keys/deploy-key-file ghp_" + fill(36))
	if want := "short /etc/keys/deploy-key-file [secret removed: GitHub login]"; out != want || len(found) != 1 || found[0] != (Match{Source: GitHubLogin}) {
		t.Errorf("%q %v", out, found)
	}
	for _, escape := range []bool{true, false} {
		var b strings.Builder
		enc := json.NewEncoder(&b)
		enc.SetEscapeHTML(escape)
		if err := enc.Encode(map[string]string{"v": "p4ss\"word\\value<>", "w": "ghp_" + fill(36)}); err != nil {
			t.Fatal(err)
		}
		out, _ := set.Redact(b.String())
		var got map[string]string
		if err := json.Unmarshal([]byte(out), &got); err != nil || got["v"] != "[secret removed: DB_PASSWORD]" {
			t.Errorf("escape %v: %q %v", escape, out, err)
		}
	}
}

func TestSecretName(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"GITHUB_TOKEN", "MISE_GITHUB_TOKEN", "OPENAI_API_KEY", "key", "A_SECRET_B", "DB_PASSWORD", "GOOGLE_APPLICATION_CREDENTIALS"} {
		if !SecretName(name) {
			t.Errorf("%s is secret", name)
		}
	}
	for _, name := range []string{"PATH", "MONKEY", "TOKENIZER", "KEYBOARD_LAYOUT"} {
		if SecretName(name) {
			t.Errorf("%s is not secret", name)
		}
	}
}

// pieces runs a text through a filter, cut at the given positions.
func pieces(set *Set, text string, cuts ...int) string {
	f := set.Filter()
	var out []byte
	last := 0
	for _, c := range append(cuts, len(text)) {
		got, _ := f.Write([]byte(text[last:c]))
		out, last = append(out, got...), c
	}
	rest, _ := f.Flush()
	return string(append(out, rest...))
}

func TestFilterFindsAValueCutAtEveryPosition(t *testing.T) {
	t.Parallel()
	known := "value-of-the-runner-token"
	set := NewSet([]Known{{Value: known, Source: RunnerToken}})
	for kind, v := range samples {
		text := "x " + v + " y " + known + " z"
		want := "x [secret removed: " + kind + "] y [secret removed: runner token] z"
		for i := range len(text) + 1 {
			if got := pieces(set, text, i); got != want {
				t.Fatalf("%s cut at %d: %q", kind, i, got)
			}
		}
	}
}

func TestFilterFindsAKeyOverManyWrites(t *testing.T) {
	t.Parallel()
	for name, key := range map[string]string{
		"lines":   pem(pemBody),
		"crlf":    strings.ReplaceAll(pem(pemBody), "\n", "\r\n"),
		"in JSON": strings.ReplaceAll(pem(pemBody), "\n", `\n`),
		"headers": pem("Proc-Type: 4,ENCRYPTED\nDEK-Info: AES-128-CBC,0123\n\n" + pemBody),
	} {
		text := "a " + key + " b"
		var cuts []int
		for i := 7; i < len(text); i += 7 {
			cuts = append(cuts, i)
		}
		if got := pieces(NewSet(nil), text, cuts...); got != "a [secret removed: private key] b" {
			t.Errorf("%s: %q", name, got)
		}
	}
}

func TestFilterReleasesAndFlushesTheHeldEnd(t *testing.T) {
	t.Parallel()
	f := NewSet(nil).Filter()
	out, _ := f.Write([]byte("password for ghp_"))
	if string(out) != "password for " || f.Held() != 4 {
		t.Fatalf("%q, held %d", out, f.Held())
	}
	if got := f.Release(); string(got) != "ghp_" || f.Held() != 0 {
		t.Fatalf("released %q, held %d", got, f.Held())
	}
	// The released bytes stay known: the rest of the token is still replaced.
	out, found := f.Write([]byte(fill(36) + " end"))
	if string(out) != "[secret removed: GitHub token] end" || len(found) != 1 {
		t.Fatalf("%q %v", out, found)
	}

	out, _ = f.Write([]byte(" and ghp_abcdefgh"))
	if string(out) != " and " || f.Release() != nil {
		t.Fatalf("a long end must stay held: %q", out)
	}
	if rest, _ := f.Flush(); string(rest) != "ghp_abcdefgh" {
		t.Fatalf("flush = %q", rest)
	}
}

func TestFilterNeverHoldsMoreThanItsLimit(t *testing.T) {
	t.Parallel()
	f := NewSet(nil).Filter()
	_, _ = f.Write([]byte("-----BEGIN " + "PRIVATE KEY-----\n"))
	for range 100 {
		_, _ = f.Write([]byte(fill(1000)))
		if f.Held() > MaxHeld {
			t.Fatalf("held %d bytes", f.Held())
		}
	}
}

func FuzzFilterCuts(f *testing.F) {
	for _, v := range samples {
		f.Add("x "+v+" y", 5, 30)
	}
	f.Add("ghp_ghp_"+fill(36)+"sk-sk-", 3, 9)
	f.Add("value-of-the-value-of-the-runner-token", 2, 20)
	set := NewSet([]Known{{Value: "value-of-the-runner-token", Source: RunnerToken}})
	f.Fuzz(func(t *testing.T, text string, a, b int) {
		n := len(text) + 1
		a, b = ((a%n)+n)%n, ((b%n)+n)%n
		a, b = min(a, b), max(a, b)
		whole, got := pieces(set, text), pieces(set, text, a, b)
		if whole != got {
			t.Errorf("cut at %d and %d: %q, whole %q", a, b, got, whole)
		}
	})
}

func TestFilterNeverReleasesMoreThanAShortEndOfASecretPrintedSlowly(t *testing.T) {
	t.Parallel()
	known := "value-of-the-runner-token-0123456789abcd"
	set := NewSet([]Known{{Value: known, Source: RunnerToken}})
	secrets := map[string]string{"runner token": known, "private key": pem(pemBody)}
	maps.Copy(secrets, samples)
	for kind, v := range secrets {
		for _, size := range []int{1, 3, 7} {
			// A silence follows every piece, so the filter is asked to release each time.
			f := set.Filter()
			var out []byte
			text := "x " + v + " y"
			for i := 0; i < len(text); i += size {
				got, _ := f.Write([]byte(text[i:min(i+size, len(text))]))
				out = append(append(out, got...), f.Release()...)
			}
			rest, _ := f.Flush()
			shown, after, found := strings.Cut(string(append(out, rest...)), "[secret removed: "+kind+"]")
			if !found || after != " y" || !strings.HasPrefix(shown, "x ") || !strings.HasPrefix(v, shown[2:]) || len(shown[2:]) >= ShortEnd {
				t.Errorf("%s in pieces of %d: %q then %q", kind, size, shown, after)
			}
		}
	}
}
