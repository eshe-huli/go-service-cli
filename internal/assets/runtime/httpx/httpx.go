// Package httpx implements the one supported JSON transport boundary: strict
// decoding, edge types for money, identifiers and times, failures that keep
// their meaning, correlation IDs and one access log line per request.
package httpx

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"gsvc.local/cli/internal/assets/runtime/fault"
	"gsvc.local/cli/internal/assets/runtime/id"
	"gsvc.local/cli/internal/assets/runtime/money"
	"gsvc.local/cli/internal/assets/runtime/validate"
)

const MaxBodyBytes = 1 << 20

// CorrelationHeader carries one request's correlation ID in and out.
const CorrelationHeader = "X-Correlation-ID"

// DecodeJSON requires exactly one object, rejects duplicate/unknown keys, nulls
// for required fields and bodies over the limit. Required bool/int fields may
// legitimately contain false/zero; presence is validated independently.
func DecodeJSON(w http.ResponseWriter, r *http.Request, out any, required ...string) error {
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/json" {
		return fault.New(fault.Unsupported, "Content-Type must be application/json")
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxBodyBytes))
	if err != nil {
		return fault.New(fault.Invalid, "body is unreadable or exceeds 1 MiB")
	}
	d := json.NewDecoder(bytes.NewReader(body))
	tok, err := d.Token()
	if err != nil || tok != json.Delim('{') {
		return fault.New(fault.Invalid, "body must be a JSON object")
	}
	allowed := map[string]bool{}
	for _, key := range required {
		allowed[key] = true
	}
	present := map[string]bool{}
	for d.More() {
		tok, err = d.Token()
		if err != nil {
			return fault.New(fault.Invalid, "invalid JSON object")
		}
		key, ok := tok.(string)
		if !ok || present[key] {
			return fault.New(fault.Invalid, "duplicate JSON field")
		}
		if !allowed[key] {
			return fault.New(fault.Invalid, "unknown JSON field: "+key)
		}
		var raw json.RawMessage
		if err = d.Decode(&raw); err != nil {
			return fault.New(fault.Invalid, "invalid JSON value")
		}
		if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
			return fault.New(fault.Invalid, "null fields are not supported")
		}
		present[key] = true
	}
	if _, err = d.Token(); err != nil {
		return fault.New(fault.Invalid, "invalid JSON object")
	}
	var extra any
	if err = d.Decode(&extra); err != io.EOF {
		return fault.New(fault.Invalid, "body must contain exactly one JSON object")
	}
	var missing Fields
	for _, key := range required {
		if !present[key] {
			missing.Check(key, errors.New("is required"))
		}
	}
	if err = missing.Err(); err != nil {
		return err
	}
	d = json.NewDecoder(bytes.NewReader(body))
	d.DisallowUnknownFields()
	if err = d.Decode(out); err != nil {
		return fault.New(fault.Invalid, "body contains unknown fields or invalid field types")
	}
	return nil
}

// Fields collects every invalid field, so one response names them all.
type Fields struct{ list []fault.FieldError }

// Check records field as invalid when err is not nil. Messages of fault errors
// are kept; other errors come from this runtime's own parsers and are safe.
func (f *Fields) Check(field string, err error) {
	if err == nil {
		return
	}
	message := err.Error()
	var fe *fault.Error
	if errors.As(err, &fe) {
		if len(fe.Fields) > 0 {
			for _, nested := range fe.Fields {
				f.list = append(f.list, fault.FieldError{Field: field + "." + nested.Field, Message: nested.Message})
			}
			return
		}
		message = fe.Message
	}
	f.list = append(f.list, fault.FieldError{Field: field, Message: strings.TrimPrefix(message, field+" ")})
}

// Err is an invalid-input fault naming every recorded field, or nil.
func (f *Fields) Err() error {
	if len(f.list) == 0 {
		return nil
	}
	return fault.InvalidFields(f.list)
}

func Query(r *http.Request, allowed ...string) (url.Values, error) {
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return nil, fault.New(fault.Invalid, "invalid query string")
	}
	keys := map[string]bool{}
	for _, k := range allowed {
		keys[k] = true
	}
	for k, v := range q {
		if !keys[k] || len(v) != 1 {
			return nil, fault.New(fault.Invalid, "unknown or repeated query field: "+k)
		}
	}
	return q, nil
}
func String(q url.Values, key string) (string, error) {
	v, ok := q[key]
	if !ok || len(v) != 1 || strings.TrimSpace(v[0]) == "" {
		return "", fault.New(fault.Invalid, key+" is required")
	}
	return v[0], nil
}
func Int64(q url.Values, key string) (int64, error) {
	s, err := String(q, key)
	if err != nil {
		return 0, err
	}
	v, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0, fault.New(fault.Invalid, key+" must be an int64")
	}
	return v, nil
}
func Bool(q url.Values, key string) (bool, error) {
	s, err := String(q, key)
	if err != nil {
		return false, err
	}
	if s != "true" && s != "false" {
		return false, fault.New(fault.Invalid, key+" must be true or false")
	}
	return s == "true", nil
}

// UUID reads one canonical UUID query value.
func UUID(q url.Values, key string) (id.UUID, error) {
	s, err := String(q, key)
	if err != nil {
		return id.Nil, err
	}
	return ParseUUID(s)
}

// Time reads one RFC 3339 query value.
func Time(q url.Values, key string) (time.Time, error) {
	s, err := String(q, key)
	if err != nil {
		return time.Time{}, err
	}
	return ParseTime(s)
}

// Decimal reads one exact decimal query value.
func Decimal(q url.Values, key string) (string, error) {
	s, err := String(q, key)
	if err != nil {
		return "", err
	}
	return s, CheckDecimal(s)
}

// ParseUUID reads the canonical text form of a UUID.
func ParseUUID(s string) (id.UUID, error) {
	u, err := id.Parse(s)
	if err != nil {
		return id.Nil, fault.New(fault.Invalid, err.Error())
	}
	return u, nil
}

// ParseTime reads an RFC 3339 time, such as 2026-12-18T09:30:00Z.
func ParseTime(s string) (time.Time, error) {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return time.Time{}, fault.New(fault.Invalid, "must be an RFC 3339 time, such as 2026-12-18T09:30:00Z")
	}
	return t, nil
}

// FormatTime is the contract form of a time: RFC 3339 in UTC.
func FormatTime(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

// CheckDecimal accepts exact decimal text such as "1.25".
func CheckDecimal(s string) error {
	if !validate.Decimal(s) {
		return fault.New(fault.Invalid, "must be a decimal string, such as 1.25")
	}
	return nil
}

// Money is an amount at the edge: exact decimal text and an ISO 4217 code,
// such as {"amount": "19.99", "currency": "USD"}. Never a JSON number.
type Money struct {
	Amount   string `json:"amount"`
	Currency string `json:"currency"`
}

// Value is the exact amount, or why the edge form is not one.
func (m Money) Value() (money.Money, error) {
	v, err := money.Parse(m.Amount, m.Currency)
	switch {
	case err == nil:
		return v, nil
	case errors.Is(err, money.ErrUnsupportedCurrency):
		return money.Money{}, fault.New(fault.Invalid, "currency is not supported")
	case errors.Is(err, money.ErrAmountOutOfRange):
		return money.Money{}, fault.New(fault.Invalid, "amount is out of range")
	}
	return money.Money{}, fault.New(fault.Invalid, "amount must be exact decimal text with no more decimals than the currency allows")
}

// MoneyFrom is the wire form of an amount.
func MoneyFrom(m money.Money) Money {
	return Money{Amount: m.Decimal(), Currency: string(m.Currency())}
}

func JSON(w http.ResponseWriter, status int, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		Failure(w, errors.New("response serialization failed"))
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_, _ = w.Write(append(b, '\n'))
}

type fieldProblem struct {
	Field   string `json:"field"`
	Message string `json:"message"`
}
type problem struct {
	Code    string         `json:"code"`
	Message string         `json:"message"`
	Fields  []fieldProblem `json:"fields,omitempty"`
}

// classify maps a failure to its status and the only text a client may see.
func classify(err error) (int, problem) {
	status, p := http.StatusInternalServerError, problem{Code: "internal_error", Message: "internal error"}
	var f *fault.Error
	switch {
	case errors.As(err, &f):
		switch f.Kind {
		case fault.Invalid:
			status = http.StatusBadRequest
		case fault.NotFound:
			status = http.StatusNotFound
		case fault.Conflict:
			status = http.StatusConflict
		case fault.Forbidden:
			status = http.StatusForbidden
		case fault.Unauthenticated:
			status = http.StatusUnauthorized
		case fault.NotImplemented:
			status = http.StatusNotImplemented
		case fault.RuleViolated:
			status = http.StatusUnprocessableEntity
		case fault.Unavailable:
			status = http.StatusServiceUnavailable
		case fault.Unsupported:
			status = http.StatusUnsupportedMediaType
		}
		if status != http.StatusInternalServerError {
			p = problem{Code: string(f.Kind), Message: f.Message}
			for _, fe := range f.Fields {
				p.Fields = append(p.Fields, fieldProblem{Field: fe.Field, Message: fe.Message})
			}
		}
	case errors.Is(err, context.DeadlineExceeded):
		status, p = http.StatusGatewayTimeout, problem{Code: "deadline_exceeded", Message: "operation timed out"}
	case errors.Is(err, context.Canceled):
		status, p = http.StatusRequestTimeout, problem{Code: "request_canceled", Message: "request was canceled"}
	}
	return status, p
}

// Failure writes err without request context. Generated routes use Fail, which
// logs with the request's correlation ID.
func Failure(w http.ResponseWriter, err error) {
	status, p := classify(err)
	if status == http.StatusInternalServerError {
		slog.Error("request failed", "error", err)
	}
	JSON(w, status, map[string]any{"error": p})
}

// Fail writes err as the client may see it and logs what the client may not.
func Fail(w http.ResponseWriter, r *http.Request, err error) {
	status, p := classify(err)
	logger := loggerFrom(r.Context())
	switch status {
	case http.StatusInternalServerError:
		logger.ErrorContext(r.Context(), "request failed", "error", err)
	case http.StatusServiceUnavailable:
		logger.WarnContext(r.Context(), "request refused", "error", err)
	}
	JSON(w, status, map[string]any{"error": p})
}

// Recover is a final boundary for unexpected panics. Normal failures are errors.
func Recover(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if v := recover(); v != nil {
				slog.Error("request panic", "panic", v)
				Failure(w, errors.New("unexpected panic"))
			}
		}()
		next.ServeHTTP(w, r)
	})
}

type record struct {
	correlationID string
	caller        string
	logger        *slog.Logger
}
type recordKey struct{}

func recordFrom(ctx context.Context) *record {
	rec, _ := ctx.Value(recordKey{}).(*record)
	return rec
}

func loggerFrom(ctx context.Context) *slog.Logger {
	if rec := recordFrom(ctx); rec != nil && rec.logger != nil {
		return rec.logger
	}
	return slog.Default()
}

// CorrelationID is this request's correlation ID, or "" outside a request.
func CorrelationID(ctx context.Context) string {
	if rec := recordFrom(ctx); rec != nil {
		return rec.correlationID
	}
	return ""
}

// NoteCaller names the verified caller in the request's access log line.
func NoteCaller(ctx context.Context, subject string) {
	if rec := recordFrom(ctx); rec != nil && subject != "" {
		rec.caller = subject
	}
}

// WithCorrelation adds each log record's correlation ID from its context.
func WithCorrelation(h slog.Handler) slog.Handler { return correlated{h} }

type correlated struct{ slog.Handler }

func (c correlated) Handle(ctx context.Context, r slog.Record) error {
	if id := CorrelationID(ctx); id != "" {
		r.AddAttrs(slog.String("correlation_id", id))
	}
	return c.Handler.Handle(ctx, r)
}
func (c correlated) WithAttrs(attrs []slog.Attr) slog.Handler {
	return correlated{c.Handler.WithAttrs(attrs)}
}
func (c correlated) WithGroup(name string) slog.Handler { return correlated{c.Handler.WithGroup(name)} }

// Observe gives each request a correlation ID (kept from the caller when well
// formed), recovers panics and writes one access log line with the route
// pattern, status, duration and verified caller. Paths and bodies are not
// logged: they can carry personal data.
func Observe(logger *slog.Logger, next http.Handler) http.Handler {
	if logger == nil {
		logger = slog.Default()
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started := time.Now()
		rec := &record{correlationID: r.Header.Get(CorrelationHeader), logger: logger}
		if !wellFormedCorrelation(rec.correlationID) {
			rec.correlationID = id.NewV4().String()
		}
		w.Header().Set(CorrelationHeader, rec.correlationID)
		inner := r.WithContext(context.WithValue(r.Context(), recordKey{}, rec))
		sw := &statusWriter{ResponseWriter: w}
		defer func() {
			if v := recover(); v != nil {
				logger.ErrorContext(inner.Context(), "request panic", "panic", v)
				if sw.status == 0 {
					Fail(sw, inner, errors.New("unexpected panic"))
				}
			}
			route := inner.Pattern
			if route == "" {
				route = "unmatched"
			}
			attrs := []any{"method", r.Method, "route", route, "status", sw.code(), "duration_ms", time.Since(started).Milliseconds()}
			if rec.caller != "" {
				attrs = append(attrs, "caller", rec.caller)
			}
			logger.InfoContext(inner.Context(), "request", attrs...)
		}()
		next.ServeHTTP(sw, inner)
	})
}

func wellFormedCorrelation(s string) bool {
	if len(s) == 0 || len(s) > 128 {
		return false
	}
	for _, c := range s {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '.' || c == ':') {
			return false
		}
	}
	return true
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (s *statusWriter) WriteHeader(code int) {
	if s.status == 0 {
		s.status = code
	}
	s.ResponseWriter.WriteHeader(code)
}
func (s *statusWriter) Write(b []byte) (int, error) {
	if s.status == 0 {
		s.status = http.StatusOK
	}
	return s.ResponseWriter.Write(b)
}
func (s *statusWriter) code() int {
	if s.status == 0 {
		return http.StatusOK
	}
	return s.status
}

// Unwrap lets http.ResponseController reach the underlying writer.
func (s *statusWriter) Unwrap() http.ResponseWriter { return s.ResponseWriter }
