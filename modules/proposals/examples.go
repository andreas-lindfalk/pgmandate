package proposals

import (
	"encoding/json"

	"github.com/andreas-lindfalk/pgmandate/modules/facts"
	"github.com/andreas-lindfalk/pgmandate/modules/mandates"
	"github.com/andreas-lindfalk/pgmandate/pkg/events"
	"github.com/andreas-lindfalk/pgmandate/pkg/injection"
	"github.com/andreas-lindfalk/pgmandate/sign"
)

// Tests a mandate carries (docs/design-try-second-round.md, 6): an example
// is judged as an execution would judge a proposal with its payload under
// that mandate alone, with the code an execution uses, in its order: the
// gate, the facts, then the mandate. It is judged as the first proposal of
// its month, so the budget, an "at most" and a cap per key are not asked,
// nor whether the action is connected: an example tests the rule, not the
// plumbing or the counts.

// ExamplePayloadError says why an agent could not propose an example's
// payload, nil when it could: an example whose payload does not fit its
// action is refused when it is given, whatever it expects, since a wait
// that waits because its payload is malformed tests nothing.
func ExamplePayloadError(action Action, payload json.RawMessage) error {
	_, _, err := checkPayload(action, payload)
	return err
}

// JudgeExample is what an execution would record of a proposal of the
// example's payload and facts under the mandate alone: "" when it would
// be allowed, otherwise the reason it would wait for a person, with, for a
// condition not met, the comparisons that stood in the way and the values
// they found. found is false when the action is not registered.
//
// The proposal is the one Propose would store: the payload as the action's
// schema keeps it, the risk the action assesses for it, and high risk with
// a flag when it holds text that would steer a model. Its facts, for an
// action that declares facts, are taken as attested now, by a key the
// action trusts and from the system of record; an example without facts is
// a proposal whose facts were never attested.
func JudgeExample(action Action, found bool, m mandates.Mandate, example mandates.Example) (reason string, unmet []string) {
	if !found {
		return SkipNotExecutable, nil
	}
	payload, object, err := checkPayload(action, example.Payload)
	if err != nil {
		return SkipPayloadInvalid, nil
	}
	risk := currentRisk(action, payload)
	flags := []string{}
	if len(injection.Signals(stringsOf(object)...)) > 0 {
		flags = append(flags, FlagSteeringText)
		risk = mandates.RiskHigh
	}
	// As a dry run, so that an action not connected yet is judged as the
	// rule would judge it once connected.
	proposal := Proposal{Action: action.Key, Kind: KindAction, Risk: risk, Flags: flags, Payload: payload, DryRun: true}
	if reason := WhyNotCandidate(action, proposal); reason != "" {
		return reason, nil
	}
	var check *facts.Check
	if action.Facts != nil {
		if len(example.Facts) > 0 {
			digest, err := events.Digest(payload)
			if err != nil {
				return SkipPayloadInvalid, nil
			}
			check = &facts.Check{Outcome: facts.OutcomeAttested, Facts: example.Facts, PayloadSha256: digest, Source: sign.SourceSystemOfRecord}
		}
		// Fresh, and signed by a key the action trusts, as a try judges a
		// check: the example is about the rule, not the checker.
		if reason := factsReason(action, proposal, factsSeen{check: check, forTry: true}); reason != "" {
			return reason, nil
		}
	}
	subject := subjectOf(action, proposal, check)
	reason = m.Judge(subject)
	if reason == mandates.SkipConditionUnmet {
		unmet = m.UnmetOf(subject)
	}
	return reason, unmet
}
