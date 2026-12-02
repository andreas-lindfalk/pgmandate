package deliveries_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"

	"github.com/andreas-lindfalk/pgmandate/modules/deliveries"
)

// DeliveryTimesSuite holds the database's rule for what a person must act
// on (migration 0018: mandate.delivery_needs_person, delivery_settles_from,
// delivery_sends_until) to the service's times: the overview, the inbox's
// Follow up and the alert read the one, the buttons on a proposal the other.
type DeliveryTimesSuite struct {
	IntegrationSuite
}

func TestDeliveryTimesSuite(t *testing.T) {
	suite.Run(t, new(DeliveryTimesSuite))
}

func (s *DeliveryTimesSuite) Test_TheDatabaseSaysTheServicesTimes() {
	ctx := context.Background()
	notAfter := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	d := deliveries.Delivery{NotAfter: notAfter}
	var settles, sends time.Time
	s.Require().NoError(s.W.Pg.App.QueryRow(ctx, `SELECT mandate.delivery_settles_from($1), mandate.delivery_sends_until($1)`, notAfter).Scan(&settles, &sends))
	s.Require().True(d.SettleAfter().Equal(settles), "settled from: Go %s, SQL %s", d.SettleAfter(), settles)
	s.Require().True(d.SendAgainBefore().Equal(sends), "sent again until: Go %s, SQL %s", d.SendAgainBefore(), sends)

	needs := func(status string, in time.Duration) bool {
		var out bool
		s.Require().NoError(s.W.Pg.App.QueryRow(ctx, `SELECT mandate.delivery_needs_person($1, now() + $2::interval)`, status, in.String()).Scan(&out))
		return out
	}
	s.Require().True(needs(deliveries.StatusUnknown, -time.Hour), "an unknown outcome needs a person, whenever it ended")
	s.Require().True(needs(deliveries.StatusNotSent, time.Minute), "never sent, and it may be sent again")
	s.Require().False(needs(deliveries.StatusNotSent, deliveries.RequestTimeout-time.Second), "never sent, past sending again: final")
	for _, final := range []string{deliveries.StatusRefused, deliveries.StatusDone, deliveries.StatusPending} {
		s.Require().False(needs(final, time.Hour), final)
	}
}
