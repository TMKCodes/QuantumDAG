package lrucache

import "testing"

// TestConcurrentWeightedStaysWithinBudgetAndAccountsWeight pins that the cache evicts
// least-recently-used entries until both its count and weight budget hold, that its running weight
// is the sum of the weights given to Add, and that re-adds and removals keep that sum.
func TestConcurrentWeightedStaysWithinBudgetAndAccountsWeight(t *testing.T) {
	// Entries of weight 40 against a budget of 100: two fit although the count limit allows ten.
	c := NewConcurrentWeighted[int](10, 100, false)
	for i := range 6 {
		c.Add(newTestHash(t, byte(i)), i, 40)
		if c.Weight() > 100 || c.Weight() != c.Len()*40 {
			t.Fatalf("after %d adds: %d entries weigh %d", i+1, c.Len(), c.Weight())
		}
	}
	if c.Len() != 2 {
		t.Fatalf("cache holds %d entries, want 2", c.Len())
	}
	for i := range 4 {
		if c.Has(newTestHash(t, byte(i))) {
			t.Fatalf("entry %d should have been evicted", i)
		}
	}
	if value, ok := c.Get(newTestHash(t, 5)); !ok || value != 5 {
		t.Fatalf("Get(5) = %d, %v", value, ok)
	}

	// Get promoted 5, so a new entry evicts 4.
	c.Add(newTestHash(t, 6), 6, 40)
	if c.Has(newTestHash(t, 4)) || !c.Has(newTestHash(t, 5)) {
		t.Fatalf("eviction ignored recency")
	}

	// Many light entries are bounded by the count limit.
	c.Clear()
	if c.Len() != 0 || c.Weight() != 0 {
		t.Fatalf("Clear left %d entries weighing %d", c.Len(), c.Weight())
	}
	for i := range 20 {
		c.Add(newTestHash(t, byte(i)), i, 1)
	}
	if c.Len() != 10 || c.Weight() != 10 {
		t.Fatalf("light entries: %d entries weigh %d, want 10 and 10", c.Len(), c.Weight())
	}

	// Re-adding a key replaces its weight without double-counting, an entry over the whole budget is
	// dropped along with the old value under its key, and Remove releases its weight.
	c.Add(newTestHash(t, 19), 19, 50)
	if c.Len() != 10 || c.Weight() != 59 {
		t.Fatalf("re-add: %d entries weigh %d, want 10 and 59", c.Len(), c.Weight())
	}
	c.Add(newTestHash(t, 19), 19, 101)
	if c.Has(newTestHash(t, 19)) || c.Len() != 9 || c.Weight() != 9 {
		t.Fatalf("over-budget add: %d entries weigh %d, want 9 and 9", c.Len(), c.Weight())
	}
	c.Remove(newTestHash(t, 18))
	if c.Has(newTestHash(t, 18)) || c.Len() != 8 || c.Weight() != 8 {
		t.Fatalf("Remove: %d entries weigh %d, want 8 and 8", c.Len(), c.Weight())
	}
}
