module github.com/your-username/platform-demo/order-service

go 1.22

require (
	go.opentelemetry.io/otel v1.24.0
	go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp v1.24.0
	go.opentelemetry.io/otel/sdk v1.24.0
	go.opentelemetry.io/otel/trace v1.24.0
	go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp v0.49.0
	github.com/prometheus/client_golang v1.19.0
)
