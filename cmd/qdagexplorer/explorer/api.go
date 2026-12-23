package explorer

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/pkg/errors"
)

const (
	requestTimeout    = 30 * time.Second
	maxRequestBody    = 200 << 10
	minCompressedSize = 500
	maxCachedAnswers  = 1000
)

// apiError is an error that is the caller's, or that they can do something about.
type apiError struct {
	status  int
	message string
	maxAge  int // seconds the answer may be cached
}

func (e *apiError) Error() string { return e.message }

func notFound(format string, args ...any) error {
	return &apiError{status: http.StatusNotFound, message: fmt.Sprintf(format, args...), maxAge: 3}
}

// answer is what an endpoint returns: a value for JSON, or a body as it is.
type answer struct {
	value       any
	body        []byte
	contentType string
	// maxAge is for how many seconds the answer may be cached; 0 for not at all.
	maxAge   int
	fromNode bool
}

func plainText(text string) *answer {
	return &answer{body: []byte(text), contentType: "text/plain; charset=utf-8"}
}

// call is one request to an endpoint.
type call struct {
	*http.Request
	view *View
}

type endpoint struct {
	method, path string
	summary      string
	group        string
	parameters   []parameter
	body         string // an example of the request's body
	deprecated   bool
	handle       func(*call) (*answer, error)
	// cacheFor keeps the answer in the program, for endpoints that read a lot of the index.
	cacheFor time.Duration
}

type parameter struct {
	name, description string
	kind              string // string, integer or boolean
	fallback          string
	required          bool
}

func (c *call) text(name, fallback string) string {
	if values, ok := c.URL.Query()[name]; ok {
		return values[0]
	}
	return fallback
}

func (c *call) boolean(name string, fallback bool) (bool, error) {
	switch strings.ToLower(c.text(name, strconv.FormatBool(fallback))) {
	case "true", "1", "yes", "on":
		return true, nil
	case "false", "0", "no", "off":
		return false, nil
	}
	return false, badRequest("%s has to be true or false", name)
}

func (c *call) number(name string, fallback, lowest, highest uint64) (uint64, error) {
	text := c.text(name, "")
	if text == "" {
		return fallback, nil
	}
	number, err := strconv.ParseUint(text, 10, 64)
	if err != nil || number < lowest || number > highest {
		return 0, badRequest("%s has to be a number from %d to %d", name, lowest, highest)
	}
	return number, nil
}

func (c *call) requiredNumber(name string) (uint64, error) {
	if c.text(name, "") == "" {
		return 0, badRequest("%s is missing", name)
	}
	return c.number(name, 0, 0, ^uint64(0)>>1)
}

func (c *call) hash(name string) (Hash, error) {
	hash, err := ParseHash(strings.ToLower(c.PathValue(name)))
	if err != nil {
		return hash, badRequest("%q is not a hash, which has 64 hex digits", c.PathValue(name))
	}
	return hash, nil
}

// answerCache keeps the answers of the endpoints that read a lot.
type answerCache struct {
	mutex   sync.Mutex
	answers map[string]*cachedAnswer
}

type cachedAnswer struct {
	mutex   sync.Mutex // held while the answer is made, so that it is made once
	answer  *answer
	expires time.Time
}

func newAnswerCache() *answerCache { return &answerCache{answers: make(map[string]*cachedAnswer)} }

func (c *answerCache) get(key string, keepFor time.Duration, make func() (*answer, error)) (*answer, error) {
	c.mutex.Lock()
	entry, ok := c.answers[key]
	if !ok {
		if len(c.answers) >= maxCachedAnswers {
			clear(c.answers)
		}
		entry = &cachedAnswer{}
		c.answers[key] = entry
	}
	c.mutex.Unlock()

	entry.mutex.Lock()
	defer entry.mutex.Unlock()
	if entry.answer != nil && time.Now().Before(entry.expires) {
		return entry.answer, nil
	}
	made, err := make()
	if err != nil {
		return nil, err
	}
	entry.answer, entry.expires = made, time.Now().Add(keepFor)
	return made, nil
}

// Handler answers the whole API.
func (e *Explorer) Handler() http.Handler {
	mux := http.NewServeMux()
	endpoints := e.endpoints()
	for _, endpoint := range endpoints {
		mux.HandleFunc(endpoint.method+" "+endpoint.path, func(writer http.ResponseWriter, request *http.Request) {
			e.serve(writer, request, endpoint)
		})
	}
	documentation := newDocumentation(e, endpoints)
	mux.HandleFunc("GET /openapi.json", documentation.serveOpenAPI)
	mux.HandleFunc("GET /docs", documentation.servePage)
	mux.HandleFunc("GET /{$}", func(writer http.ResponseWriter, request *http.Request) {
		// Not http.Redirect, which makes it "/docs": behind a proxy the API can be below another path
		writer.Header().Set("Location", "docs")
		writer.WriteHeader(http.StatusFound)
	})
	mux.HandleFunc("GET /live", e.serveLive)
	mux.Handle("/ws/socket.io/", e.sockets)
	mux.Handle("/socket.io/", e.sockets)

	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		header := writer.Header()
		header.Set("Access-Control-Allow-Origin", "*")
		header.Set("Access-Control-Expose-Headers", "X-Data-Source, X-Page-Count")
		header.Set("X-Content-Type-Options", "nosniff")
		if request.Method == http.MethodOptions {
			header.Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
			header.Set("Access-Control-Allow-Headers", "Content-Type")
			header.Set("Access-Control-Max-Age", "86400")
			writer.WriteHeader(http.StatusNoContent)
			return
		}
		request.Body = http.MaxBytesReader(writer, request.Body, maxRequestBody)
		mux.ServeHTTP(writer, request)
	})
}

func (e *Explorer) serve(writer http.ResponseWriter, request *http.Request, endpoint *endpoint) {
	ctx, cancel := context.WithTimeout(request.Context(), requestTimeout)
	defer cancel()
	run := func() (*answer, error) {
		view := e.store.View()
		defer view.Close()
		result, err := endpoint.handle(&call{Request: request.WithContext(ctx), view: view})
		if err != nil || endpoint.cacheFor == 0 || result.body != nil {
			return result, err
		}
		// What is kept is kept as text, not made again for everyone
		body, err := json.Marshal(result.value)
		return &answer{body: body, contentType: "application/json", maxAge: result.maxAge}, errors.WithStack(err)
	}
	var result *answer
	var err error
	if endpoint.cacheFor > 0 {
		// Only the parameters the endpoint has, so that made up ones do not fill the cache
		cacheKey, query := request.URL.Path, request.URL.Query()
		for _, parameter := range endpoint.parameters {
			cacheKey += "&" + query.Get(parameter.name)
		}
		result, err = e.answers.get(cacheKey, endpoint.cacheFor, run)
	} else {
		result, err = run()
	}
	if err != nil {
		writeError(writer, request, err)
		return
	}

	header := writer.Header()
	if result.maxAge > 0 {
		header.Set("Cache-Control", fmt.Sprintf("public, max-age=%d", result.maxAge))
	} else {
		header.Set("Cache-Control", "no-store")
	}
	if !result.fromNode {
		header.Set("X-Data-Source", "Database")
	}
	body, contentType := result.body, result.contentType
	if body == nil {
		body, err = json.Marshal(result.value)
		if err != nil {
			writeError(writer, request, errors.WithStack(err))
			return
		}
		contentType = "application/json"
	}
	writeBody(writer, request, http.StatusOK, contentType, body)
}

func writeError(writer http.ResponseWriter, request *http.Request, err error) {
	status, message, maxAge := http.StatusInternalServerError, "The explorer made a mistake. It is in its log.", 0
	var known *apiError
	switch {
	case errors.As(err, &known):
		status, message, maxAge = known.status, known.message, known.maxAge
	case errors.Is(err, ErrNodeUnavailable):
		status, message = http.StatusServiceUnavailable, "The node does not answer right now. Try again in a moment."
	case request.Context().Err() != nil:
		return // Nobody is waiting for it any more
	default:
		log.Errorf("%s %s: %+v", request.Method, request.URL.Path, err)
	}
	if maxAge > 0 {
		writer.Header().Set("Cache-Control", fmt.Sprintf("public, max-age=%d", maxAge))
	} else {
		writer.Header().Set("Cache-Control", "no-store")
	}
	body, _ := json.Marshal(map[string]string{"detail": message})
	writeBody(writer, request, status, "application/json", body)
}

var gzipWriters = sync.Pool{New: func() any {
	writer, _ := gzip.NewWriterLevel(nil, gzip.BestSpeed)
	return writer
}}

func writeBody(writer http.ResponseWriter, request *http.Request, status int, contentType string, body []byte) {
	header := writer.Header()
	header.Set("Content-Type", contentType)
	header.Add("Vary", "Accept-Encoding")
	if len(body) >= minCompressedSize && strings.Contains(request.Header.Get("Accept-Encoding"), "gzip") {
		var compressed bytes.Buffer
		compressor := gzipWriters.Get().(*gzip.Writer)
		compressor.Reset(&compressed)
		_, _ = compressor.Write(body)
		_ = compressor.Close()
		gzipWriters.Put(compressor)
		header.Set("Content-Encoding", "gzip")
		body = compressed.Bytes()
	}
	header.Set("Content-Length", strconv.Itoa(len(body)))
	writer.WriteHeader(status)
	_, _ = writer.Write(body)
}

// serveLive streams events to a browser's EventSource: "block" for a new block, "chain" for what the selected chain
// merged or dropped, and "overview" once a second.
func (e *Explorer) serveLive(writer http.ResponseWriter, request *http.Request) {
	controller := http.NewResponseController(writer)
	_ = controller.SetWriteDeadline(time.Time{})
	header := writer.Header()
	header.Set("Content-Type", "text/event-stream")
	header.Set("Cache-Control", "no-store")
	header.Set("X-Accel-Buffering", "no")
	writer.WriteHeader(http.StatusOK)
	_, _ = writer.Write([]byte("retry: 3000\n\n"))
	if controller.Flush() != nil {
		return
	}

	events, stop := e.hub.listen()
	defer stop()
	heartbeat := time.NewTicker(20 * time.Second)
	defer heartbeat.Stop()
	for {
		var err error
		select {
		case <-request.Context().Done():
			return
		case <-e.ctx.Done():
			return
		case <-heartbeat.C:
			_, err = writer.Write([]byte(": still here\n\n"))
		case event, ok := <-events:
			if !ok {
				return
			}
			_, err = fmt.Fprintf(writer, "event: %s\ndata: %s\n\n", event.Name, event.Data)
		}
		if err != nil || controller.Flush() != nil {
			return
		}
	}
}
