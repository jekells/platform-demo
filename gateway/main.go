package main

import (
	"context"
	"log"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.21.0"
)

// --- Prometheus metrics ---

var (
	gatewayRequestsTotal = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "gateway_http_requests_total",
		Help: "Total HTTP requests received by the gateway",
	}, []string{"method", "path", "status"})

	gatewayRequestDuration = prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Name:    "gateway_http_request_duration_seconds",
		Help:    "HTTP request duration at the gateway",
		Buckets: prometheus.DefBuckets,
	}, []string{"method", "path"})
)

func init() {
	prometheus.MustRegister(gatewayRequestsTotal, gatewayRequestDuration)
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
			semconv.ServiceNameKey.String("gateway"),
			semconv.ServiceVersionKey.String("0.1.0"),
		)),
	)
	otel.SetTracerProvider(tp)
	return func() { _ = tp.Shutdown(ctx) }
}

// --- Instrumented status writer ---

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (sw *statusWriter) WriteHeader(code int) {
	sw.status = code
	sw.ResponseWriter.WriteHeader(code)
}

// --- Proxy builder ---

// newProxy creates a reverse proxy to target, wrapping the transport with
// otelhttp so trace context is forwarded in outgoing requests.
func newProxy(target string) http.Handler {
	u, err := url.Parse(target)
	if err != nil {
		log.Fatalf("invalid upstream URL %q: %v", target, err)
	}
	proxy := httputil.NewSingleHostReverseProxy(u)
	proxy.Transport = otelhttp.NewTransport(http.DefaultTransport)
	return proxy
}

// withMetrics wraps a handler with Prometheus instrumentation.
func withMetrics(path string, h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rw := &statusWriter{ResponseWriter: w, status: 200}
		h.ServeHTTP(rw, r)
		gatewayRequestsTotal.WithLabelValues(r.Method, path, http.StatusText(rw.status)).Inc()
		gatewayRequestDuration.WithLabelValues(r.Method, path).Observe(time.Since(start).Seconds())
	})
}

// --- Health ---

func handleHealth(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"status":"ok","service":"gateway"}`))
}

// --- Main ---

func main() {
	ctx := context.Background()
	shutdown := initTracer(ctx)
	defer shutdown()

	userSvcURL := os.Getenv("USER_SERVICE_URL")
	if userSvcURL == "" {
		userSvcURL = "http://localhost:8081"
	}

	orderSvcURL := os.Getenv("ORDER_SERVICE_URL")
	if orderSvcURL == "" {
		orderSvcURL = "http://localhost:8082"
	}

	userProxy := newProxy(userSvcURL)
	orderProxy := newProxy(orderSvcURL)

	mux := http.NewServeMux()

	// Health & metrics
	mux.HandleFunc("GET /health", handleHealth)
	mux.Handle("GET /metrics", promhttp.Handler())

	// Route /users/* → user-service
	mux.Handle("/users/", withMetrics("/users/*",
		otelhttp.NewHandler(userProxy, "proxy-user-service")))
	mux.Handle("/users", withMetrics("/users",
		otelhttp.NewHandler(userProxy, "proxy-user-service")))

	// Route /orders/* → order-service
	mux.Handle("/orders/", withMetrics("/orders/*",
		otelhttp.NewHandler(orderProxy, "proxy-order-service")))
	mux.Handle("/orders", withMetrics("/orders",
		otelhttp.NewHandler(orderProxy, "proxy-order-service")))

	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	log.Printf("gateway listening on :%s  (user-svc=%s  order-svc=%s)", port, userSvcURL, orderSvcURL)
	if err := http.ListenAndServe(":"+port, mux); err != nil {
		log.Fatal(err)
	}
}
