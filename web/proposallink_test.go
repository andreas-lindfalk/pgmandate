package web

import (
	"io/fs"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// The Evidence table links an event's subject to where it is shown, by what
// the subject is: the server looks the id up and says whether it is a
// proposal, an agent, a mandate, an action or a person (api.subjectsOf). A
// link by the event's type went wrong before: proposal.rapid_approvals has
// the person who approved as its subject, and a prefix match on "proposal."
// opened the inbox on a person id. This test holds the table to the kind,
// and the server to writing that event about the person.
func TestTheEvidenceTableLinksBySubjectKind(t *testing.T) {
	page, err := os.ReadFile("src/pages/EvidencePage.tsx")
	require.NoError(t, err)
	src := string(page)
	start := strings.Index(src, "function subjectLink(e: Event): string | null {")
	require.GreaterOrEqual(t, start, 0, "EvidencePage.tsx has no subjectLink")
	end := strings.Index(src[start:], "\n}\n")
	link := src[start : start+end]
	require.Contains(t, link, "switch (e.subjectKind) {")
	require.Contains(t, link, "case \"proposal\":\n      return `/inbox/${e.subjectId}?view=history`;", "only a proposal opens the inbox on its id")
	require.Contains(t, src, "const link = subjectLink(e);")
	require.NotContains(t, src, "proposalEvents", "a link by the event's type")
	require.NotRegexp(t, `startsWith\("(proposal|delivery)\.`, src, "a link by a prefix of the event's type")

	written := regexp.MustCompile(`Type: +"([a-z_]+\.[a-z_]+)",\s*SubjectId: +([A-Za-z_][A-Za-z0-9_.]*(?:\[\d+\])?)`)
	root := os.DirFS("..")
	seen := map[string]string{}
	err = fs.WalkDir(root, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case "gen", "node_modules", "web", ".git":
				return fs.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		data, err := fs.ReadFile(root, path)
		if err != nil {
			return err
		}
		for _, m := range written.FindAllStringSubmatch(string(data), -1) {
			seen[m[1]] = m[2]
		}
		return nil
	})
	require.NoError(t, err)
	require.Equal(t, "personId", seen["proposal.rapid_approvals"], "the server writes proposal.rapid_approvals about the person who approved")
}
