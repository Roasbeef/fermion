package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRangeCommand(t *testing.T) {
	const projection = "testdata/projection.json"
	object := filepath.Join(t.TempDir(), "sample.frc")
	build := []string{"build", "-projection", projection, "-out", object}
	if err := run(build, io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	original, err := os.ReadFile(object)
	if err != nil {
		t.Fatal(err)
	}
	if err := run(build, io.Discard, io.Discard); err == nil {
		t.Fatal("build replaced an existing object")
	}
	after, err := os.ReadFile(object)
	if err != nil || !bytes.Equal(original, after) {
		t.Fatalf("existing object changed: %v", err)
	}

	verify := []string{"verify", "-projection", projection, "-object", object}
	for _, test := range []struct {
		script string
		result string
	}{
		{"54", "possible match"},
		{"55", "authenticated negative"},
	} {
		var stdout bytes.Buffer
		if err := run(append(verify, "-script", test.script), &stdout, io.Discard); err != nil {
			t.Fatal(err)
		}
		const commitment = "88524efb2eb37730ac888925e82fccaecf35de8276b55f2b24d43bb4bae82a56"
		if got := stdout.String(); !strings.Contains(got, commitment) || !strings.HasSuffix(got, test.result+"\n") {
			t.Fatalf("script %s produced %q", test.script, got)
		}
	}

	original[len(original)-1] ^= 1
	if err := os.WriteFile(object, original, 0600); err != nil {
		t.Fatal(err)
	}
	var stdout bytes.Buffer
	if err := run(verify, &stdout, io.Discard); err == nil || stdout.Len() != 0 {
		t.Fatalf("malformed object produced %q, err = %v", stdout.String(), err)
	}
}

func TestProjectionRequiresBothScriptGroups(t *testing.T) {
	file := filepath.Join(t.TempDir(), "incomplete.json")
	raw, err := os.ReadFile("testdata/projection.json")
	if err != nil {
		t.Fatal(err)
	}
	raw = bytes.Replace(raw, []byte(`"spent_prev_outputs": ["", "53", "51"]`), []byte(`"spent_prev_outputs": null`), 1)
	if err := os.WriteFile(file, raw, 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := loadProjection(file); err == nil {
		t.Fatal("projection with missing previous output scripts was accepted")
	}
}
