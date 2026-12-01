package sign

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Checks and facts (docs/design-facts.md). pgmandate asks an action's
// checker for facts with a check it signs, and the checker answers with
// facts it signs with its own key. Both are signed under prefixes of their
// own, so neither can be taken for a delivery, nor a delivery for either.

// Headers a check and its answer carry. A check also carries
// HeaderTimestamp and HeaderSignature, as a delivery does.
const (
	HeaderCheckId        = "Mandate-Check-Id"
	HeaderFactsSignature = "Mandate-Facts-Signature"
)

// CheckVersion is the version of the check and of its answer.
const CheckVersion = 1

// Kinds of a check and of its answer.
const (
	KindCheck = "check"
	// KindFacts is a checker's answer with facts; KindRefused its answer
	// for a payload that names nothing it holds, or a time it cannot
	// answer for.
	KindFacts   = "facts"
	KindRefused = "refused"
)

// Where a checker read its facts.
const (
	SourceSystemOfRecord = "system_of_record"
	SourceReplica        = "replica"
)

// The prefixes of the signed bytes. A check's names its audience, so a
// checker verifies one only with its own configured audience.
const (
	checkPrefix = "pgmandate-check-v1."
	factsPrefix = "pgmandate-facts-v1."
)

// signatureVersion starts a check's signature header.
const checkSignatureVersion = "check-v1"

// SignCheck returns the signature header for a check sent at the timestamp
// to a checker of the audience: check-v1 kid=<key id> sig=<base64>.
func (s *Signer) SignCheck(audience string, timestamp int64, body []byte) string {
	sig := ed25519.Sign(s.private, checkBytes(audience, strconv.FormatInt(timestamp, 10), body))
	return checkSignatureVersion + " kid=" + s.kid + " sig=" + base64.StdEncoding.EncodeToString(sig)
}

func checkBytes(audience, timestamp string, body []byte) []byte {
	out := make([]byte, 0, len(checkPrefix)+len(audience)+len(timestamp)+2+len(body))
	out = append(out, checkPrefix...)
	out = append(out, audience...)
	out = append(out, '.')
	out = append(out, timestamp...)
	out = append(out, '.')
	return append(out, body...)
}

// VerifyCheck checks a check's timestamp and signature headers against the
// raw body, for a checker configured with the audience, before anything is
// parsed: a key pgmandate publishes, a signature that holds over the check
// prefix and this audience, and a timestamp within Tolerance of now.
func VerifyCheck(keys KeySet, audience, timestampHeader, signatureHeader string, body []byte, now time.Time) error {
	if audience == "" {
		return fmt.Errorf("%w: the checker has no audience configured", ErrInvalid)
	}
	timestampText := strings.TrimSpace(timestampHeader)
	timestamp, err := strconv.ParseInt(timestampText, 10, 64)
	if err != nil || strconv.FormatInt(timestamp, 10) != timestampText {
		return fmt.Errorf("%w: bad timestamp", ErrInvalid)
	}
	if delta := now.Unix() - timestamp; delta > int64(Tolerance.Seconds()) || delta < -int64(Tolerance.Seconds()) {
		return fmt.Errorf("%w: timestamp outside the tolerance", ErrInvalid)
	}
	fields := strings.Fields(signatureHeader)
	if len(fields) != 3 || fields[0] != checkSignatureVersion || !strings.HasPrefix(fields[1], "kid=") || !strings.HasPrefix(fields[2], "sig=") {
		return fmt.Errorf("%w: the header is not check-v1 kid=… sig=…", ErrInvalid)
	}
	key, ok := keys[strings.TrimPrefix(fields[1], "kid=")]
	if !ok {
		return ErrUnknownKey
	}
	sig, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(fields[2], "sig="))
	if err != nil || !ed25519.Verify(key, checkBytes(audience, timestampText, body), sig) {
		return ErrInvalid
	}
	return nil
}

// Check is the body of a check: which proposal, its action and payload,
// and the time the facts are asked as of, or none for now.
type Check struct {
	Version       int             `json:"version"`
	Kind          string          `json:"kind"`
	Audience      string          `json:"audience"`
	TenantId      string          `json:"tenantId"`
	CheckId       string          `json:"checkId"`
	ProposalId    string          `json:"proposalId"`
	Action        string          `json:"action"`
	Payload       json.RawMessage `json:"payload"`
	PayloadSha256 string          `json:"payloadSha256"`
	AsOf          *time.Time      `json:"asOf"`
	NotAfter      time.Time       `json:"notAfter"`
}

// ErrNotForChecker is returned for a verified check that is not for this
// checker, or no longer valid.
var ErrNotForChecker = errors.New("the check is not for this checker")

// ReadCheck reads a verified check's body and checks it is a version 1
// check for this checker's audience and tenant, which the checker is
// configured with and never takes from the request, with the check id of
// the header, a notAfter still ahead and an asOf, if any, not in the
// checker's future. The checker then refuses a check id it has answered.
func ReadCheck(body []byte, checkIdHeader, audience, tenantId string, now time.Time) (Check, error) {
	var c Check
	if err := json.Unmarshal(body, &c); err != nil {
		return Check{}, fmt.Errorf("%w: %w", ErrNotForChecker, err)
	}
	switch {
	case c.Version != CheckVersion:
		return Check{}, fmt.Errorf("%w: version %d", ErrNotForChecker, c.Version)
	case c.Kind != KindCheck:
		return Check{}, fmt.Errorf("%w: kind %q", ErrNotForChecker, c.Kind)
	case c.Audience != audience || audience == "":
		return Check{}, fmt.Errorf("%w: another audience", ErrNotForChecker)
	case c.TenantId != tenantId || tenantId == "":
		return Check{}, fmt.Errorf("%w: another tenant", ErrNotForChecker)
	case c.CheckId == "" || c.CheckId != strings.TrimSpace(checkIdHeader):
		return Check{}, fmt.Errorf("%w: the check id differs from the header's", ErrNotForChecker)
	case c.ProposalId == "" || c.Action == "" || c.PayloadSha256 == "":
		return Check{}, fmt.Errorf("%w: no proposal, action or payload digest", ErrNotForChecker)
	case c.NotAfter.IsZero() || !now.Before(c.NotAfter):
		return Check{}, fmt.Errorf("%w: past its notAfter", ErrNotForChecker)
	case c.AsOf != nil && c.AsOf.After(now):
		return Check{}, fmt.Errorf("%w: asOf is in the future", ErrNotForChecker)
	}
	return c, nil
}

// Answer is a checker's signed answer to a check: the facts, or a
// refusal with its reason. It echoes the check, so facts kept apart from
// pgmandate still say which proposal and payload they were checked for.
type Answer struct {
	Version       int        `json:"version"`
	Kind          string     `json:"kind"`
	CheckId       string     `json:"checkId"`
	Audience      string     `json:"audience"`
	TenantId      string     `json:"tenantId"`
	ProposalId    string     `json:"proposalId"`
	Action        string     `json:"action"`
	PayloadSha256 string     `json:"payloadSha256"`
	AsOf          *time.Time `json:"asOf"`
	// Source is where the facts were read, SourceSystemOfRecord or
	// SourceReplica; facts only.
	Source string          `json:"source,omitempty"`
	Facts  json.RawMessage `json:"facts,omitempty"`
	// Reason is a refusal's reason, a JSON object.
	Reason    json.RawMessage `json:"reason,omitempty"`
	CheckedAt time.Time       `json:"checkedAt"`
}

// AnswerTo starts an answer that echoes the check.
func AnswerTo(c Check, kind string, checkedAt time.Time) Answer {
	return Answer{
		Version: CheckVersion, Kind: kind, CheckId: c.CheckId, Audience: c.Audience, TenantId: c.TenantId,
		ProposalId: c.ProposalId, Action: c.Action, PayloadSha256: c.PayloadSha256, AsOf: c.AsOf, CheckedAt: checkedAt,
	}
}

// SignFacts returns the facts signature header for an answer checked at
// the time: t=<unix seconds>,kid=<key id>,sig=<base64>, over the facts
// prefix, the timestamp and the exact body.
func (s *Signer) SignFacts(checkedAt time.Time, body []byte) string {
	t := strconv.FormatInt(checkedAt.Unix(), 10)
	sig := ed25519.Sign(s.private, factsBytes(t, body))
	return "t=" + t + ",kid=" + s.kid + ",sig=" + base64.StdEncoding.EncodeToString(sig)
}

func factsBytes(timestamp string, body []byte) []byte {
	out := make([]byte, 0, len(factsPrefix)+len(timestamp)+1+len(body))
	out = append(out, factsPrefix...)
	out = append(out, timestamp...)
	out = append(out, '.')
	return append(out, body...)
}

// VerifyFacts checks an answer's facts signature header against the raw
// body under the keys an action trusts, and returns the key id and the
// signed time. Whether the time is fresh, and equals the body's checkedAt,
// is the caller's to check.
func VerifyFacts(keys KeySet, header string, body []byte) (string, int64, error) {
	parts := strings.Split(strings.TrimSpace(header), ",")
	if len(parts) != 3 || !strings.HasPrefix(parts[0], "t=") || !strings.HasPrefix(parts[1], "kid=") || !strings.HasPrefix(parts[2], "sig=") {
		return "", 0, fmt.Errorf("%w: the header is not t=…,kid=…,sig=…", ErrInvalid)
	}
	timestampText := strings.TrimPrefix(parts[0], "t=")
	timestamp, err := strconv.ParseInt(timestampText, 10, 64)
	if err != nil || strconv.FormatInt(timestamp, 10) != timestampText {
		return "", 0, fmt.Errorf("%w: bad timestamp", ErrInvalid)
	}
	kid := strings.TrimPrefix(parts[1], "kid=")
	key, ok := keys[kid]
	if !ok {
		return kid, 0, ErrUnknownKey
	}
	sig, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(parts[2], "sig="))
	if err != nil || !ed25519.Verify(key, factsBytes(timestampText, body), sig) {
		return kid, 0, ErrInvalid
	}
	return kid, timestamp, nil
}
