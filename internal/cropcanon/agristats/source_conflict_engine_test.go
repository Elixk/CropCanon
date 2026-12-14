package agristats

import (
	"context"
	"testing"
)

func TestSourceConflictEngine(t *testing.T) {
	engine, err := NewEngine(conflictFixture(t))
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()
	for _, q := range []string{"巴西2021年甘蔗产量是多少？", "2021年全球甘蔗产量排名前五的国家"} {
		res, err := engine.Query(context.Background(), q)
		if err != nil {
			t.Fatal(err)
		}
		if !res.Matched || !res.SourceConflict || res.OutOfRange || res.SummaryMarkdown == "" ||
			res.SQL != "" || res.ChartSpec != nil || len(res.Rows) != 0 || res.RowCount != 0 {
			t.Fatalf("unsafe response for %s: %+v", q, res)
		}
	}
	res, err := engine.Query(context.Background(), "巴西2023年甘蔗产量是多少？")
	if err != nil || !res.Matched || res.SourceConflict || res.RowCount != 1 {
		t.Fatalf("normal year failed: %+v, %v", res, err)
	}
}
