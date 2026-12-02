package notifications

import (
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/andreas-lindfalk/pgmandate/modules/mandates"
	"github.com/andreas-lindfalk/pgmandate/modules/proposals"
)

// An owner names agents and actions; even so, a name cannot ping a channel
// or break out of the formatting in either tool.
func TestRenderEscapes(t *testing.T) {
	s := &Service{publicUrl: "https://pgmandate.example"}
	m := Message{ProposalId: uuid.New(), Action: "refunds.issue", Risk: "medium", Agent: "<!channel> & @everyone *bot*", Reason: "condition_not_met"}

	slack := s.render(KindSlack, m)["text"].(string)
	require.Contains(t, slack, "&lt;!channel&gt; &amp; @everyone *bot*")
	require.NotContains(t, slack, "<!channel>")
	require.Contains(t, slack, "Why: It does not meet the condition of any mandate that covers it.")
	require.Contains(t, slack, "<https://pgmandate.example/inbox/"+m.ProposalId.String()+"|Open it in pgmandate>")

	discord := s.render(KindDiscord, m)
	content := discord["content"].(string)
	require.Contains(t, content, `\<!channel> & @`+"\u200b"+`everyone \*bot\*`)
	require.NotContains(t, content, "@everyone")
	require.Equal(t, map[string]any{"parse": []string{}}, discord["allowed_mentions"])

	refused := s.render(KindSlack, Message{ProposalId: m.ProposalId, Action: "a.b", Risk: "low", Agent: "x", Reason: proposals.SkipRefused + "permission_denied"})["text"].(string)
	require.Contains(t, refused, " Why: The database refused to carry it out under its own rules (permission_denied).")
	refusedOnDiscord := s.render(KindDiscord, Message{ProposalId: m.ProposalId, Action: "a.b", Risk: "low", Agent: "x", Reason: proposals.SkipRefused + "permission_denied"})["content"].(string)
	require.Contains(t, refusedOnDiscord, `(permission\_denied)`, "the reason is escaped as every value is")
	unknown := s.render(KindSlack, Message{ProposalId: m.ProposalId, Action: "a.b", Risk: "low", Agent: "x", Reason: "some_new_reason"})["text"].(string)
	require.Contains(t, unknown, "Why: It waits for a person (some_new_reason).", "a reason this version does not know is said to wait, with its code")
	bare := (&Service{}).render(KindSlack, Message{ProposalId: m.ProposalId, Action: "a.b", Risk: "low", Agent: "x"})["text"].(string)
	require.NotContains(t, bare, "Why")
	require.NotContains(t, bare, "Open it")
}

// Every reason a proposal can wait for is said in a person's words, from
// the one table the web app and the agent's answers read too.
func TestEveryRecordedReasonHasWords(t *testing.T) {
	recorded := []string{
		mandates.SkipNoMandate, mandates.SkipRiskAbove, mandates.SkipBudgetSpent, mandates.SkipConditionUnmet,
		proposals.SkipFlagged, proposals.SkipNotExecutable, proposals.SkipActionFailed, proposals.SkipExecutionFailed,
		proposals.SkipAgentRevoked, proposals.SkipActionChanged, proposals.SkipPayloadInvalid, proposals.SkipActionRemoved,
		proposals.SkipNotConnected, proposals.SkipFactsMissing, proposals.SkipFactsStale, proposals.SkipFactsKeyRemoved,
		proposals.SkipFactsMismatch, proposals.SkipFactsNotFromRecord, proposals.SkipConditionReadsClaims,
	}
	s := &Service{}
	for _, reason := range recorded {
		words := proposals.ReasonOf(reason).Person
		require.NotEqual(t, reason, words, "%s has words", reason)
		text := s.render(KindSlack, Message{ProposalId: uuid.New(), Action: "a.b", Risk: "low", Agent: "x", Reason: reason})["text"].(string)
		require.Contains(t, text, "Why: "+words, reason)
	}
}
