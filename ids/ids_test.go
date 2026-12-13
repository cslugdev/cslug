package ids_test

import (
	"regexp"
	"slices"
	"testing"

	"github.com/cslugdev/cslug/ids"
)

func TestV7FormatAndOrder(t *testing.T) {
	re := regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
	var got []string
	for range 5000 {
		got = append(got, ids.New())
	}
	for _, id := range got[:10] {
		if !re.MatchString(id) {
			t.Fatal(id)
		}
	}
	if !slices.IsSorted(got) {
		t.Fatal("not in creation order")
	}
	slices.Sort(got)
	if len(slices.Compact(got)) != 5000 {
		t.Fatal("duplicates")
	}
}
