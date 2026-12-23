package explorer

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/pkg/errors"
)

const (
	priceInterval = time.Minute
	priceMaxAge   = 15 * time.Minute
)

// priceSource reads the coin's price from whatever service the operator names. Without one there is no price: a
// coin's market is not something an explorer can know by itself, least of all a fork's.
type priceSource struct {
	url, field string

	mutex sync.Mutex
	price float64
	at    time.Time
}

func newPriceSource(url, field string) *priceSource { return &priceSource{url: url, field: field} }

// current returns the price in dollars, if there is one that is not too old.
func (p *priceSource) current() (float64, bool) {
	p.mutex.Lock()
	defer p.mutex.Unlock()
	return p.price, !p.at.IsZero() && time.Since(p.at) < priceMaxAge
}

func (p *priceSource) run(ctx context.Context) {
	if p.url == "" {
		return
	}
	client := &http.Client{Timeout: 15 * time.Second}
	for ctx.Err() == nil {
		price, err := p.fetch(ctx, client)
		if err != nil {
			log.Warnf("Cannot read the price: %s", err)
		} else {
			p.mutex.Lock()
			p.price, p.at = price, time.Now()
			p.mutex.Unlock()
		}
		sleep(ctx, priceInterval)
	}
}

func (p *priceSource) fetch(ctx context.Context, client *http.Client) (float64, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, p.url, nil)
	if err != nil {
		return 0, errors.WithStack(err)
	}
	response, err := client.Do(request)
	if err != nil {
		return 0, errors.WithStack(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return 0, errors.Errorf("the price service answers %s", response.Status)
	}
	var value any
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&value); err != nil {
		return 0, errors.WithStack(err)
	}
	return priceAt(value, p.field)
}

// priceAt follows a path such as "data.0.usd" through JSON to a positive number.
func priceAt(value any, path string) (float64, error) {
	if path != "" {
		for _, step := range strings.Split(path, ".") {
			switch container := value.(type) {
			case map[string]any:
				value = container[step]
			case []any:
				index, err := strconv.Atoi(step)
				if err != nil || index < 0 || index >= len(container) {
					return 0, errors.Errorf("the price service's answer has no %q", path)
				}
				value = container[index]
			default:
				return 0, errors.Errorf("the price service's answer has no %q", path)
			}
		}
	}
	price, ok := value.(float64)
	if text, isText := value.(string); isText {
		parsed, err := strconv.ParseFloat(text, 64)
		price, ok = parsed, err == nil
	}
	if !ok || !(price > 0) {
		return 0, errors.Errorf("the price service's answer has no price at %q", path)
	}
	return price, nil
}
