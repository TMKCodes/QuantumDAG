package explorer

import (
	"encoding/json"
	"testing"
)

func TestPriceAt(t *testing.T) {
	for _, test := range []struct {
		body, path string
		expected   float64
	}{
		{`{"price": 0.5}`, "price", 0.5},
		{`{"data": [{"usd": "0.25"}]}`, "data.0.usd", 0.25},
		{`3`, "", 3},
		{`{"price": 0}`, "price", 0},
		{`{"price": "NaN"}`, "price", 0},
		{`{"price": 1}`, "price.usd", 0},
		{`[1]`, "1", 0},
		{`{}`, "price", 0},
	} {
		var value any
		if err := json.Unmarshal([]byte(test.body), &value); err != nil {
			t.Fatal(err)
		}
		price, err := priceAt(value, test.path)
		if price != test.expected || (err == nil) != (test.expected > 0) {
			t.Errorf("%s at %q: %f, %v", test.body, test.path, price, err)
		}
	}
}
