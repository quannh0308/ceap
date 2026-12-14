//go:build smoke

package smoke

import (
	"context"
	"os"
	"strings"
	"testing"
)

func TestQuestionsAreMinedFromEachDataset(t *testing.T) {
	ids := strings.Fields(os.Getenv("CEAP_SMOKE_QUESTIONS"))
	if len(ids) == 0 {
		t.Skip("set CEAP_SMOKE_QUESTIONS to the dataset ids to mine, for example olist_orders_full online_retail_full")
	}
	ctx := context.Background()
	c := newTokenClient(ctx, t)
	seen := map[string]string{}
	for _, id := range ids {
		res, err := c.ListDatasetQuestionsWithResponse(ctx, id)
		if err != nil || res.JSON200 == nil {
			t.Fatalf("questions of %s: %v %s", id, err, res.Body)
		}
		if len(res.JSON200.Questions) == 0 {
			t.Fatalf("%s: no questions", id)
		}
		for _, r := range res.JSON200.Reads {
			t.Logf("%s reads %s v%d", id, r.Dataset, r.Version)
		}
		for _, q := range res.JSON200.Questions {
			t.Logf("%s [%s %.2f] %s | %s", id, q.Kind, q.Score, q.Question, q.Finding)
		}
		top := res.JSON200.Questions[0].Question
		if other, ok := seen[top]; ok {
			t.Fatalf("%s and %s share the top question %q", id, other, top)
		}
		seen[top] = id
	}
}
