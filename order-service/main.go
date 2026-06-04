package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.21.0"
)

// --- Models ---

type Order struct {
	ID        string    `json:"id"`
	UserID    string    `json:"user_id"`
	Item      string    `json:"item"`
	Amount    float64   `json:"amount"`
	CreatedAt time.Time `json:"created_at"`
}

// --- In-memory store ---

type store struct {
	mu     sync.RWMutex
	orders map[string]Order
}

func newStore() *store {
	return &store{orders: make(map[string]Order)}
}

// --- Prometheus metrics ---

var (
	httpRequestsTotal = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "order_service_http_requests_total",
		Help: "Total HTTP requests to order-service",
	}, []string{"method", "path", "status"})

	httpRequestDuration = prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Name:    "order_service_http_request_duration_seconds",
		Help:    "HTTP request duration for order-service",
		Buckets: prometheus.DefBuckets,
	}, []string{"method", "path"})

	userServiceCallsTotal = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "order_service_user_lookup_total",
		Help: "Total calls made to user-service for validation",
	}, []string{"result"}) // result: "found" | "not_found" | "error"
)

func init() {
	prometheus.MustRegister(httpRequestsTotal, httpRequestDuration, userServiceCallsTotal)
}

// --- OpenTelemetry setup ---

func initTracer(ctx context.Context) func() {
	collectorURL := os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT")
	if collectorURL == "" {
		collectorURL = "localhost:4318"
	}

	exp, err := otlptracehttp.New(ctx,
		otlptracehttp.WithEndpoint(collectorURL),
		otlptracehttp.WithInsecure(),
	)
	if err != nil {
		log.Printf("warn: could not create OTLP exporter: %v — tracing disabled", err)
		return func() {}
	}

	tp := sdktrace.NewTracerProvider(
		sdktrace.WithBatcher(exp),
		sdktrace.WithResource(resource.NewWithAttributes(
			semconv.SchemaURL,
			semconv.ServiceNameKey.String("order-service"),
			semconv.ServiceVersionKey.String("0.1.0"),
		)),
	)
	otel.SetTracerProvider(tp)
	return func() { _ = tp.Shutdown(ctx) }
}

// --- User validation (calls user-service) ---

// httpClient is instrumented with otelhttp so trace context propagates
// automatically to user-service — this is what makes distributed traces work.
var httpClient = &http.Client{
	Transport: otelhttp.NewTransport(http.DefaultTransport),
	Timeout:   3 * time.Second,
}

func validateUser(ctx context.Context, userID string) (bool, error) {
	userSvcURL := os.Getenv("USER_SERVICE_URL")
	if userSvcURL == "" {
		userSvcURL = "http://localhost:8081"
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		fmt.Sprintf("%s/users/%s", userSvcURL, userID), nil)
	if err != nil {
		return false, err
	}

	resp, err := httpClient.Do(req)
	if err != nil {
		userServiceCallsTotal.WithLabelValues("error").Inc()
		return false, fmt.Errorf("user-service unreachable: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		userServiceCallsTotal.WithLabelValues("not_found").Inc()
		return false, nil
	}
	if resp.StatusCode != http.StatusOK {
		userServiceCallsTotal.WithLabelValues("error").Inc()
		return false, fmt.Errorf("user-service returned %d", resp.StatusCode)
	}

	userServiceCallsTotal.WithLabelValues("found").Inc()
	return true, nil
}

// --- Instrumented handler wrapper ---

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (sw *statusWriter) WriteHeader(code int) {
	sw.status = code
	sw.ResponseWriter.WriteHeader(code)
}

func instrument(method, path string, h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rw := &statusWriter{ResponseWriter: w, status: 200}
		h(rw, r)
		httpRequestsTotal.WithLabelValues(method, path, http.StatusText(rw.status)).Inc()
		httpRequestDuration.WithLabelValues(method, path).Observe(time.Since(start).Seconds())
	}
}

// --- Handlers ---

func (s *store) handleCreateOrder(w http.ResponseWriter, r *http.Request) {
	tracer := otel.Tracer("order-service")
	ctx, span := tracer.Start(r.Context(), "create-order")
	defer span.End()

	var o Order
	if err := json.NewDecoder(r.Body).Decode(&o); err != nil {
		http.Error(w, `{"error":"invalid body"}`, http.StatusBadRequest)
		return
	}
	if o.ID == "" || o.UserID == "" || o.Item == "" {
		http.Error(w, `{"error":"id, user_id, and item are required"}`, http.StatusBadRequest)
		return
	}

	span.SetAttributes(attribute.String("order.id", o.ID), attribute.String("order.user_id", o.UserID))

	// Validate the user exists before creating the order
	exists, err := validateUser(ctx, o.UserID)
	if err != nil {
		log.Printf("error validating user %s: %v", o.UserID, err)
		http.Error(w, `{"error":"could not validate user"}`, http.StatusServiceUnavailable)
		return
	}
	if !exists {
		http.Error(w, `{"error":"user not found"}`, http.StatusUnprocessableEntity)
		return
	}

	o.CreatedAt = time.Now()
	s.mu.Lock()
	s.orders[o.ID] = o
	s.mu.Unlock()

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(o)
}

func (s *store) handleGetOrder(w http.ResponseWriter, r *http.Request) {
	tracer := otel.Tracer("order-service")
	_, span := tracer.Start(r.Context(), "get-order")
	defer span.End()

	id := r.PathValue("id")
	span.SetAttributes(attribute.String("order.id", id))

	s.mu.RLock()
	order, ok := s.orders[id]
	s.mu.RUnlock()

	if !ok {
		http.Error(w, `{"error":"order not found"}`, http.StatusNotFound)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(order)
}

func handleHealth(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"status":"ok","service":"order-service"}`))
}

// --- Main ---

func main() {
	ctx := context.Background()
	shutdown := initTracer(ctx)
	defer shutdown()

	s := newStore()
	mux := http.NewServeMux()

	mux.HandleFunc("GET /health", handleHealth)
	mux.HandleFunc("POST /orders", instrument("POST", "/orders", s.handleCreateOrder))
	mux.HandleFunc("GET /orders/{id}", instrument("GET", "/orders/{id}", s.handleGetOrder))
	mux.Handle("GET /metrics", promhttp.Handler())

	port := os.Getenv("PORT")
	if port == "" {
		port = "8082"
	}
	log.Printf("order-service listening on :%s", port)
	if err := http.ListenAndServe(":"+port, mux); err != nil {
		log.Fatal(err)
	}
}
