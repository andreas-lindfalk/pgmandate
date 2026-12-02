package proposals

import (
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// Every skip code the modules write is in the table, in a family, with a
// sentence for a person and one for the agent; and the table words no code
// that does not exist.
func TestEverySkipCodeHasAFamilyAndWords(t *testing.T) {
	written := regexp.MustCompile(`\bSkip[A-Za-z]+\s*=\s*"([a-z_]+)"`)
	var codes []string
	for _, path := range []string{"proposals.go", "facts.go", "../mandates/mandates.go"} {
		data, err := os.ReadFile(path)
		require.NoError(t, err)
		for _, m := range written.FindAllStringSubmatch(string(data), -1) {
			if !strings.HasSuffix(m[1], "_") {
				codes = append(codes, m[1])
			}
		}
	}
	require.NotEmpty(t, codes)
	slices.Sort(codes)
	table := ReasonCodes()
	slices.Sort(table)
	require.Equal(t, codes, table, "the reason table words exactly the codes the modules write")
	for _, code := range codes {
		r := ReasonOf(code)
		require.Equal(t, code, r.Code)
		require.Contains(t, Families, r.Family, code)
		require.NotEqual(t, r.Family, FamilyLabel(r.Family), "%s's family has a label", code)
		require.True(t, strings.HasSuffix(r.Person, "."), "%s: a person's sentence ends with a period", code)
		require.Regexp(t, `^[A-Z]`, r.Person, code)
		require.Regexp(t, `^[a-z]`, r.Agent, "%s: the agent's clause starts in lower case", code)
		require.False(t, strings.HasSuffix(r.Agent, "."), code)
	}
}

func TestARefusalAndAnUnknownCodeNeedAttention(t *testing.T) {
	refused := ReasonOf(SkipRefused + "permission_denied")
	require.Equal(t, FamilyAttention, refused.Family)
	require.Contains(t, refused.Person, "(permission_denied)")
	require.Contains(t, refused.Agent, "(permission_denied)")
	unknown := ReasonOf("something_new")
	require.Equal(t, FamilyAttention, unknown.Family)
	require.Equal(t, "It waits for a person (something_new).", unknown.Person)
}

// The families group the codes as docs/model.md says.
func TestTheFamiliesGroupTheCodesAsTheModelSays(t *testing.T) {
	require.Equal(t, FamilyPersonDecides, ReasonOf(SkipNotExecutable).Family)
	require.Equal(t, FamilyBudgetSpent, ReasonOf("budget_spent").Family)
	for _, code := range []string{"no_mandate", "risk_above_mandate", "condition_not_met", "condition_reads_claims"} {
		require.Equal(t, FamilyNoMandate, ReasonOf(code).Family, code)
	}
	for _, code := range []string{SkipFactsMissing, SkipFactsStale, SkipFactsKeyRemoved, SkipFactsMismatch, SkipFactsNotFromRecord} {
		require.Equal(t, FamilyFacts, ReasonOf(code).Family, code)
	}
	for _, code := range []string{SkipFlagged, SkipActionChanged, SkipPayloadInvalid, SkipActionRemoved, SkipNotConnected, SkipAgentRevoked, SkipActionFailed, SkipExecutionFailed} {
		require.Equal(t, FamilyAttention, ReasonOf(code).Family, code)
	}
}

// docs/model.md lists every code in the row of its family, and the row
// says the family as the server labels it.
func TestTheModelPageListsEachCodeInItsFamily(t *testing.T) {
	data, err := os.ReadFile("../../docs/model.md")
	require.NoError(t, err)
	rows := map[string]string{}
	for _, line := range strings.Split(string(data), "\n") {
		if !strings.HasPrefix(line, "| ") {
			continue
		}
		cells := strings.Split(line, "|")
		if len(cells) < 4 {
			continue
		}
		for _, m := range regexp.MustCompile("`([a-z_*]+)`").FindAllStringSubmatch(cells[len(cells)-2], -1) {
			rows[m[1]] = strings.TrimSpace(cells[1])
		}
	}
	for _, code := range ReasonCodes() {
		require.Equal(t, FamilyLabel(ReasonOf(code).Family), rows[code], "docs/model.md: %s", code)
	}
	require.Equal(t, FamilyLabel(FamilyAttention), rows[SkipRefused+"*"], "docs/model.md: refused_*")
}

// A high risk proposal waits with risk_above_mandate, and no mandate can
// ever allow it: it reads as one a person always decides, as model.md says.
func TestAHighRiskProposalReadsAsOneAPersonDecides(t *testing.T) {
	high := ReasonFor("risk_above_mandate", "high")
	require.Equal(t, "risk_above_mandate", high.Code, "the code stays")
	require.Equal(t, FamilyPersonDecides, high.Family)
	require.Equal(t, "It is high risk, and a person always decides high risk.", high.Person)
	require.Contains(t, high.Agent, "a person always decides high risk")
	require.Equal(t, ReasonOf("risk_above_mandate"), ReasonFor("risk_above_mandate", "medium"), "below high, a mandate could allow it")
	require.Equal(t, ReasonOf("budget_spent"), ReasonFor("budget_spent", "high"))
}
