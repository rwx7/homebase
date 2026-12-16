package config

import (
	"os"
	"strings"
	"testing"
)

// TestApplyTOMLSectionValuesMustBeStrings: [render]/[copy]/[link] hold one path
// per target. A number, bool, array or table there is a typo, and it must fail at
// parse time with a message a person can act on — not be applied by one command
// and skipped silently by another.
func TestApplyTOMLSectionValuesMustBeStrings(t *testing.T) {
	for _, tc := range []struct {
		section string
		body    string
	}{
		{"link", "[link]\n\"out\" = 42\n"},
		{"copy", "[copy]\n\"out\" = 1.5\n"},
		{"render", "[render]\n\"out\" = true\n"},
		{"link", "[link]\n\"out\" = [\"a\"]\n"},
		{"copy", "[copy]\n\"out\" = { src = \"a\" }\n"},
	} {
		path := writeApplyTOML(t, tc.body)

		at, err := NewApplyTOML(path)
		if err == nil {
			t.Errorf("%s: parsed without an error (%+v); want a type error", tc.body, at)
			continue
		}
		if at != nil {
			t.Errorf("%s: returned a non-nil config alongside an error", tc.body)
		}
		for _, want := range []string{path, tc.section, "out", "quoted path"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("%s: error %q does not mention %q", tc.body, err.Error(), want)
			}
		}
	}
}

// TestBadPathValueMessageBlamesTheRightEntry: the scan that builds the friendly
// message runs only after the strict decode already failed, so the two things it
// must never do are accept a broken file or point at a healthy entry.
func TestBadPathValueMessageBlamesTheRightEntry(t *testing.T) {
	for _, tc := range []struct {
		name    string
		body    string
		want    string
		wantErr string // matched against the error when the scan cannot name it
	}{
		{
			name: "healthy sections around the typo",
			body: "shells = [\"zsh\"]\n[link]\n\"good\" = \"src\"\n\n# a comment\n[copy]\n\"bad\" = 7\n\"also-good\" = \"src2\"\n",
			want: `[copy] "bad" = 7`,
		},
		{
			name: "comment and spacing on the header",
			body: "[link] # targets\n\"out\" = true\n",
			want: `[link] "out" = true`,
		},
		{
			name:    "broken file the scan cannot resolve falls back to the decoder",
			body:    "version = \"1\"\nenabled = \"not a bool\"\n",
			wantErr: "parsing",
		},
		{
			// the scan must not invent a culprit: the real fault is the
			// unterminated string on the next line, which only the decoder sees
			name:    "a key holding an equals sign is not misread as a bad value",
			body:    "[link]\n\"a=b\" = \"src\"\n\"unterminated = x\n",
			wantErr: `basic strings cannot have new lines`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := writeApplyTOML(t, tc.body)

			at, err := NewApplyTOML(path)
			if err == nil {
				t.Fatalf("decoded a broken _apply.toml without an error: %+v", at)
			}
			if at != nil {
				t.Errorf("returned a config alongside an error")
			}
			if tc.want != "" && !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error %q does not name the offending entry %q", err.Error(), tc.want)
			}
			if tc.wantErr != "" && !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("error %q does not contain %q", err.Error(), tc.wantErr)
			}
			// whatever the message says, a broken file never parses
			if strings.Contains(err.Error(), "value must be a quoted path") {
				for _, section := range []string{"[render]", "[copy]", "[link]"} {
					if strings.Contains(tc.body, section) && !strings.Contains(err.Error(), section) &&
						!strings.Contains(err.Error(), "every [render]/[copy]/[link]") {
						t.Errorf("message %q blames a section the entry is not in", err.Error())
					}
				}
			}
		})
	}
}

// TestApplyTOMLSaveWritesStrings: a section written by `add-to`/`templatize` must
// round-trip as a plain string value, so a file homebase writes is one homebase
// (and a person) can read back without a type error.
func TestApplyTOMLSaveWritesStrings(t *testing.T) {
	path := writeApplyTOML(t, "")

	at, err := NewApplyTOML(path)
	if err != nil {
		t.Fatal(err)
	}
	at.SetLink("out", "src")
	at.SetTemplate("out.j2", "in.j2")
	if err := at.Save(); err != nil {
		t.Fatal(err)
	}

	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// go-toml quotes written strings with single quotes; a person's hand usually
	// uses double. Either is a string, an unquoted number is not.
	if !strings.Contains(string(body), `= "src"`) && !strings.Contains(string(body), "= 'src'") {
		t.Errorf("saved file does not hold a quoted string value: %s", body)
	}

	again, err := NewApplyTOML(path)
	if err != nil {
		t.Fatalf("re-reading a file Save wrote: %v", err)
	}
	if again.Links["out"] != "src" {
		t.Errorf("Links[out] = %q, want src", again.Links["out"])
	}
}
