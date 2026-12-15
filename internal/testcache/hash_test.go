package testcache

import (
	"slices"
	"testing"
)

func TestSelectMatchingTakesPathsAndGlobs(t *testing.T) {
	var blobs []Blob
	for _, name := range []string{"docs/guide.md", "docs/deep/page.md", "docs/drafts/x.md", "scripts/docs/build.sh", "cmd/main.go", "README.md"} {
		blobs = append(blobs, Blob{Mode: "100644", ID: "0", Path: name})
	}
	for _, each := range []struct {
		inputs, exclude, want []string
	}{
		{[]string{"docs/**"}, nil, []string{"docs/guide.md", "docs/deep/page.md", "docs/drafts/x.md"}},
		{[]string{"./docs/**", "./scripts/docs"}, []string{"docs/drafts/**"}, []string{"docs/guide.md", "docs/deep/page.md", "scripts/docs/build.sh"}},
		{[]string{"docs/*.md", "README.md"}, nil, []string{"docs/guide.md", "README.md"}},
		{[]string{"."}, []string{"docs/**", "scripts/**"}, []string{"cmd/main.go", "README.md"}},
	} {
		var got []string
		for _, blob := range SelectMatching(blobs, each.inputs, each.exclude) {
			got = append(got, blob.Path)
		}
		if !slices.Equal(got, each.want) {
			t.Errorf("inputs %v less %v: %v, want %v", each.inputs, each.exclude, got, each.want)
		}
	}
}
