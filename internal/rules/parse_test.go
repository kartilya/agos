package rules

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

type parseCase struct {
	Text   string   `json:"text"`
	Labels []string `json:"labels"`
	Want   *Parsed  `json:"want"`
	Error  *string  `json:"error"`
}

func loadParseCases(t testing.TB) []parseCase {
	raw, err := os.ReadFile("testdata/parse_cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []parseCase
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	return cases
}

func TestParseCases(t *testing.T) {
	for _, c := range loadParseCases(t) {
		t.Run(c.Text, func(t *testing.T) {
			got, err := Parse(c.Text, c.Labels)
			if c.Error != nil {
				if err == nil {
					t.Fatalf("no error, got %+v; want %q", got, *c.Error)
				}
				if err.Message != *c.Error {
					t.Errorf("error = %q, want %q", err.Message, *c.Error)
				}
				if !reflect.DeepEqual(got, Parsed{}) {
					t.Errorf("an error filled %+v; want nothing filled", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error %q", err.Message)
			}
			if c.Want == nil {
				t.Fatal("case has neither want nor error")
			}
			if !reflect.DeepEqual(got, *c.Want) {
				gj, _ := json.Marshal(got)
				wj, _ := json.Marshal(*c.Want)
				t.Errorf("got  %s\nwant %s", gj, wj)
			}
			if verr := got.Sentence.Validate(); verr != nil {
				t.Errorf("result fails Validate: %v", verr)
			}
			if !ValidAction(got.Action) {
				t.Errorf("invalid action %q", got.Action)
			}
		})
	}
}

func TestParseErrorWords(t *testing.T) {
	_, err := Parse("TV, finished, bigger than 5 GB, delete data", []string{"TV"})
	if err == nil || err.Words != "bigger than 5 GB" {
		t.Fatalf("Words = %+v, want %q", err, "bigger than 5 GB")
	}
	if err.Error() != err.Message {
		t.Errorf("Error() = %q, want the message", err.Error())
	}
	_, err = Parse("TV and Movies", []string{"TV", "Movies"})
	if err == nil || err.Words != "" {
		t.Fatalf("a clash should carry no words, got %+v", err)
	}
}

func FuzzParse(f *testing.F) {
	for _, c := range loadParseCases(f) {
		f.Add(c.Text)
	}
	labels := []string{"TV", "Movies", "4K Remux", "a, b", ""}
	f.Fuzz(func(t *testing.T, text string) {
		got, err := Parse(text, labels)
		if err != nil {
			if !reflect.DeepEqual(got, Parsed{}) {
				t.Fatalf("error %q filled %+v", err.Message, got)
			}
			if err.Message == "" {
				t.Fatal("empty error message")
			}
			return
		}
		if verr := got.Sentence.Validate(); verr != nil {
			t.Fatalf("Parse(%q) = %+v fails Validate: %v", text, got, verr)
		}
		if !ValidAction(got.Action) {
			t.Fatalf("Parse(%q) action %q", text, got.Action)
		}
	})
}
