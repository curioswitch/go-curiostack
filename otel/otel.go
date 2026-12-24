package otel

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"os"
	"sync"

	"go.opentelemetry.io/contrib/detectors/gcp"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlplog/otlploghttp"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetrichttp"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/exporters/stdout/stdoutlog"
	"go.opentelemetry.io/otel/exporters/stdout/stdoutmetric"
	"go.opentelemetry.io/otel/exporters/stdout/stdouttrace"
	"go.opentelemetry.io/otel/propagation"
	sdklog "go.opentelemetry.io/otel/sdk/log"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"

	"github.com/curioswitch/go-curiostack/config"
)

var (
	meterProvider  *sdkmetric.MeterProvider
	tracerProvider *sdktrace.TracerProvider

	initOnce sync.Once
)

// Initialize initializes the OpenTelemetry SDK with the default configuration
// and instruments globals where applicable.
func Initialize(conf config.CurioStack) {
	initOnce.Do(func() { doInitialize(conf) })
}

func doInitialize(conf config.CurioStack) {
	ctx := context.Background()

	projID := conf.GetCommon().Google.Project

	// Avoid autoexport package because we prefer to default to none, which is not easy,
	// and don't want multiple OTLP exporters included in the binary.
	res := newResource(ctx, projID)
	meterProvider = newMeterProvider(ctx, res, projID)
	otel.SetMeterProvider(meterProvider)
	tracerProvider = newTracerProvider(ctx, res, projID)
	otel.SetTracerProvider(tracerProvider)
	// Only explicit OpenTelemetry records use this provider. slog stays on stderr.
	otel.SetLoggerProvider(newLoggerProvider(ctx, res, projID))

	otel.SetTextMapPropagator(
		propagation.NewCompositeTextMapPropagator(
			propagation.TraceContext{},
			propagation.Baggage{},
		))

	http.DefaultClient = &http.Client{Transport: otelhttp.NewTransport(http.DefaultTransport)}
}

func newResource(ctx context.Context, projID string) *resource.Resource {
	// Ignore resource creation errors, our logic is simple and any error is in
	// a library out of our control. Even with errors there will generally be enough
	// information in the resource.
	res, _ := resource.New(ctx,
		resource.WithDetectors(gcp.NewDetector()),
		resource.WithTelemetrySDK(),
		resource.WithHost(),
		resource.WithContainer(),
		resource.WithProcess(),
		resource.WithOS(),
		resource.WithFromEnv(),
		resource.WithAttributes(attribute.String("gcp.project_id", projID)),
	)

	return res
}

func newTracerProvider(ctx context.Context, res *resource.Resource, projID string) *sdktrace.TracerProvider {
	exporter, err := newSpanExporter(ctx, projID)
	if err != nil {
		log.Fatalf("Failed to create span exporter: %v\n", err)
	}

	opts := []sdktrace.TracerProviderOption{
		sdktrace.WithResource(res),
	}
	if exporter != nil {
		opts = append(opts, sdktrace.WithBatcher(exporter))
	}

	return sdktrace.NewTracerProvider(opts...)
}

func newSpanExporter(ctx context.Context, projID string) (sdktrace.SpanExporter, error) {
	switch os.Getenv("OTEL_TRACES_EXPORTER") {
	case "console":
		exp, err := stdouttrace.New()
		if err != nil {
			return nil, fmt.Errorf("otel: creating stdout span exporter: %w", err)
		}
		return exp, nil
	case "otlp":
		var opts []otlptracehttp.Option
		if os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT") == "https://telemetry.googleapis.com" {
			creds, err := google.FindDefaultCredentials(ctx)
			if err == nil {
				opts = append(opts,
					otlptracehttp.WithHTTPClient(oauth2.NewClient(ctx, creds.TokenSource)),
					otlptracehttp.WithHeaders(map[string]string{
						"x-goog-user-project": projID,
					}))
			}
		} else {
			opts = append(opts, otlptracehttp.WithInsecure())
		}
		exp, err := otlptracehttp.New(ctx, opts...)
		if err != nil {
			return nil, fmt.Errorf("otel: creating otlp span exporter: %w", err)
		}
		return exp, nil
	case "none":
		fallthrough
	default:
		return nil, nil //nolint:nilnil
	}
}

func newMeterProvider(ctx context.Context, res *resource.Resource, projID string) *sdkmetric.MeterProvider {
	exporter, err := newMetricExporter(ctx, projID)
	if err != nil {
		log.Fatalf("Failed to create metric exporter: %v\n", err)
	}

	opts := []sdkmetric.Option{
		sdkmetric.WithResource(res),
	}
	if exporter != nil {
		opts = append(opts, sdkmetric.WithReader(sdkmetric.NewPeriodicReader(exporter)))
	}

	return sdkmetric.NewMeterProvider(opts...)
}

func newMetricExporter(ctx context.Context, projID string) (sdkmetric.Exporter, error) {
	switch os.Getenv("OTEL_METRICS_EXPORTER") {
	case "console":
		exp, err := stdoutmetric.New()
		if err != nil {
			return nil, fmt.Errorf("otel: creating stdout metric exporter: %w", err)
		}
		return exp, nil
	case "otlp":
		var opts []otlpmetrichttp.Option
		if os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT") == "https://telemetry.googleapis.com" {
			creds, err := google.FindDefaultCredentials(ctx)
			if err == nil {
				opts = append(opts,
					otlpmetrichttp.WithHTTPClient(oauth2.NewClient(ctx, creds.TokenSource)),
					otlpmetrichttp.WithHeaders(map[string]string{
						"x-goog-user-project": projID,
					}))
			}
		} else {
			opts = append(opts, otlpmetrichttp.WithInsecure())
		}
		exp, err := otlpmetrichttp.New(ctx, opts...)
		if err != nil {
			return nil, fmt.Errorf("otel: creating otlp metric exporter: %w", err)
		}
		return exp, nil
	case "none":
		fallthrough
	default:
		return nil, nil //nolint:nilnil
	}
}

func newLoggerProvider(ctx context.Context, res *resource.Resource, projID string) *sdklog.LoggerProvider {
	exporter, err := newLogExporter(ctx, projID)
	if err != nil {
		log.Fatalf("Failed to create log exporter: %v\n", err)
	}

	opts := []sdklog.LoggerProviderOption{sdklog.WithResource(res)}
	if exporter != nil {
		// Leave room for resource metadata under Google's 5 MiB request limit
		// even when each record approaches the 256 KiB entry limit.
		opts = append(opts, sdklog.WithProcessor(sdklog.NewBatchProcessor(exporter,
			sdklog.WithExportMaxBatchSize(16),
			sdklog.WithMaxQueueSize(128),
		)))
	}
	return sdklog.NewLoggerProvider(opts...)
}

func newLogExporter(ctx context.Context, projID string) (sdklog.Exporter, error) {
	switch os.Getenv("OTEL_LOGS_EXPORTER") {
	case "console":
		exp, err := stdoutlog.New()
		if err != nil {
			return nil, fmt.Errorf("otel: creating stdout log exporter: %w", err)
		}
		return exp, nil
	case "otlp":
		var opts []otlploghttp.Option
		if os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT") == "https://telemetry.googleapis.com" {
			creds, err := google.FindDefaultCredentials(ctx)
			if err == nil {
				opts = append(opts,
					otlploghttp.WithHTTPClient(oauth2.NewClient(ctx, creds.TokenSource)),
					otlploghttp.WithHeaders(map[string]string{"x-goog-user-project": projID}))
			}
		}
		exp, err := otlploghttp.New(ctx, opts...)
		if err != nil {
			return nil, fmt.Errorf("otel: creating otlp log exporter: %w", err)
		}
		return exp, nil
	default:
		return nil, nil //nolint:nilnil
	}
}
