package main
 
import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"os"
	"sync"
	"time"
 
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.21.0"
)
 
// --- Models ---
 
type User struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Email     string    `json:"email"`
	CreatedAt time.Time `json:"created_at"`
}
 
// --- In-memory store ---
 
type store struct {
	mu    sync.RWMutex
	users map[string]User
}
 
func newStore() *store {
	s := &store{users: make(map[string]User)}
	// seed a couple of users so the demo works out of the box
	s.users["u1"] = User{ID: "u1", Name: "Alice", Email: "alice@example.com", CreatedAt: time.Now()}
	s.users["u2"] = User{ID: "u2", Name: "Bob", Email: "bob@example.com", CreatedAt: time.Now()}
	return s
}
 
// --- Prometheus metrics ---
 
var (
	httpRequestsTotal = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "user_service_http_requests_total",
		Help: "Total HTTP requests to user-service",
	}, []string{"method", "path", "status"})
 
	httpRequestDuration = prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Name:    "user_service_http_request_duration_seconds",
		Help:    "HTTP request duration for user-service",
		Buckets: prometheus.DefBuckets,
	}, []string{"method", "path"})
)
 
func init() {
	prometheus.MustRegister(httpRequestsTotal, httpRequestDuration)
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
			semconv.ServiceNameKey.String("user-service"),
			semconv.ServiceVersionKey.String("0.1.0"),
		)),
	)
	otel.SetTracerProvider(tp)
	return func() { _ = tp.Shutdown(ctx) }
}
 
// --- Instrumented handler wrapper ---
 
func instrument(method, path string, h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rw := &statusWriter{ResponseWriter: w, status: 200}
		h(rw, r)
		dur := time.Since(start).Seconds()
		status := http.StatusText(rw.status)
		httpRequestsTotal.WithLabelValues(method, path, status).Inc()
		httpRequestDuration.WithLabelValues(method, path).Observe(dur)
	}
}
 
type statusWriter struct {
	http.ResponseWriter
	status int
}
 
func (sw *statusWriter) WriteHeader(code int) {
	sw.status = code
	sw.ResponseWriter.WriteHeader(code)
}
 
// --- Handlers ---
 
func (s *store) handleGetUser(w http.ResponseWriter, r *http.Request) {
	tracer := otel.Tracer("user-service")
	ctx, span := tracer.Start(r.Context(), "get-user")
	defer span.End()
 
	id := r.PathValue("id")
	span.SetAttributes(attribute.String("user.id", id))
 
	s.mu.RLock()
	user, ok := s.users[id]
	s.mu.RUnlock()
 
	if !ok {
		span.SetAttributes(attribute.Bool("user.found", false))
		http.Error(w, `{"error":"user not found"}`, http.StatusNotFound)
		return
	}
 
	span.SetAttributes(attribute.Bool("user.found", true))
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(user)
	_ = ctx
}
 
func (s *store) handleCreateUser(w http.ResponseWriter, r *http.Request) {
	tracer := otel.Tracer("user-service")
	_, span := tracer.Start(r.Context(), "create-user")
	defer span.End()
 
	var u User
	if err := json.NewDecoder(r.Body).Decode(&u); err != nil {
		http.Error(w, `{"error":"invalid body"}`, http.StatusBadRequest)
		return
	}
	if u.ID == "" || u.Name == "" {
		http.Error(w, `{"error":"id and name are required"}`, http.StatusBadRequest)
		return
	}
	u.CreatedAt = time.Now()
 
	s.mu.Lock()
	s.users[u.ID] = u
	s.mu.Unlock()
 
	span.SetAttributes(attribute.String("user.id", u.ID))
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(u)
}
 
func handleHealth(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"status":"ok","service":"user-service"}`))
}
 
// --- Main ---
 
func main() {
	ctx := context.Background()
	shutdown := initTracer(ctx)
	defer shutdown()
 
	s := newStore()
	mux := http.NewServeMux()
 
	mux.HandleFunc("GET /health", handleHealth)
	mux.HandleFunc("GET /users/{id}", instrument("GET", "/users/{id}", s.handleGetUser))
	mux.HandleFunc("POST /users", instrument("POST", "/users", s.handleCreateUser))
	mux.Handle("GET /metrics", promhttp.Handler())
 
	port := os.Getenv("PORT")
	if port == "" {
		port = "8081"
	}
	log.Printf("user-service listening on :%s", port)
	if err := http.ListenAndServe(":"+port, mux); err != nil {
		log.Fatal(err)
	}
}