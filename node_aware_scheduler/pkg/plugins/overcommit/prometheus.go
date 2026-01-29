package overcommit

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// Prometheus config
	PrometheusMaxRetries   = 3
	PrometheusRetryDelay   = 2 * time.Second
	PrometheusQueryTimeout = 10 * time.Second
	PrometheusURL          = "http://prometheus-kube-prometheus-prometheus.default.svc:9090"
)

var (
	// Pool for string builders
	stringBuilderPool = sync.Pool{
		New: func() interface{} {
			return &strings.Builder{}
		},
	}
)

// PrometheusResponse structures
type PrometheusResponse struct {
	Data   PrometheusData `json:"data"`
	Status string         `json:"status"`
}

type PrometheusData struct {
	Result     []PrometheusResult `json:"result"`
	ResultType string             `json:"resultType"`
}

type PrometheusResult struct {
	Metric map[string]interface{} `json:"metric"`
	Value  []interface{}          `json:"value"`
}

// queryNodeMetrics queries all metrics for a node in parallel
func (pl *Overcommit) queryNodeMetrics(ctx context.Context, nodeName string, l0Host string) (NodeMetrics, error) {
	var metrics NodeMetrics
	var wg sync.WaitGroup

	// Determine number of queries
	numQueries := 4
	if l0Host != "" {
		numQueries = 5
	}

	errs := make([]error, numQueries)
	wg.Add(numQueries)

	go func() {
		defer wg.Done()
		metrics.CPUUtilization, errs[0] = pl.queryPrometheusWithRetry(ctx, buildCPUUtilizationQuery(nodeName))
	}()

	go func() {
		defer wg.Done()
		metrics.PodCount, errs[1] = pl.queryPrometheusWithRetry(ctx, buildPodCountQuery(nodeName))
	}()

	go func() {
		defer wg.Done()
		metrics.AllocatableCPU, errs[2] = pl.queryPrometheusWithRetry(ctx, buildAllocatableCPUQuery(nodeName))
	}()

	go func() {
		defer wg.Done()
		metrics.RequestedCPU, errs[3] = pl.queryPrometheusWithRetry(ctx, buildRequestedCPUQuery(nodeName))
	}()

	// NEW: Query L0 hypervisor CPU if available
	if l0Host != "" {
		go func() {
			defer wg.Done()
			query := buildL0HypervisorCPUQuery(l0Host)
			if query != "" {
				metrics.L0HypervisorCPU, errs[4] = pl.queryPrometheusWithRetry(ctx, query)
			}
		}()
	}

	wg.Wait()

	if errs[0] != nil {
		return metrics, fmt.Errorf("failed to query CPU utilization: %w", errs[0])
	}

	if errs[2] != nil {
		return metrics, fmt.Errorf("failed to query allocatable CPU: %w", errs[2])
	}

	// L0 query errors are non-fatal - just continue without it
	if numQueries == 5 && errs[4] != nil {
		metrics.L0HypervisorCPU = 0
	}

	return metrics, nil
}

// Query builders using sync.Pool for efficiency
func buildCPUUtilizationQuery(nodeName string) string {
	b := stringBuilderPool.Get().(*strings.Builder)
	b.Reset()
	b.WriteString("100 - (avg by (instance) (irate(node_cpu_seconds_total{mode='idle'}[1m])) * 100) * on(instance) group_left(nodename) (node_uname_info{nodename=~'(?i:(")
	b.WriteString(nodeName)
	b.WriteString("))')")
	query := b.String()
	stringBuilderPool.Put(b)
	return query
}

func buildPodCountQuery(nodeName string) string {
	b := stringBuilderPool.Get().(*strings.Builder)
	b.Reset()
	b.WriteString("count(kube_pod_info{node='")
	b.WriteString(nodeName)
	b.WriteString("'})")
	query := b.String()
	stringBuilderPool.Put(b)
	return query
}

func buildAllocatableCPUQuery(nodeName string) string {
	b := stringBuilderPool.Get().(*strings.Builder)
	b.Reset()
	b.WriteString("kube_node_status_allocatable{resource='cpu', node='")
	b.WriteString(nodeName)
	b.WriteString("'}")
	query := b.String()
	stringBuilderPool.Put(b)
	return query
}

func buildRequestedCPUQuery(nodeName string) string {
	b := stringBuilderPool.Get().(*strings.Builder)
	b.Reset()
	b.WriteString("sum(kube_pod_container_resource_requests{resource='cpu', node='")
	b.WriteString(nodeName)
	b.WriteString("'})")
	query := b.String()
	stringBuilderPool.Put(b)
	return query
}

// NEW: buildL0HypervisorCPUQuery builds query for L0 hypervisor host CPU usage
func buildL0HypervisorCPUQuery(l0HostInstance string) string {
	if l0HostInstance == "" {
		return ""
	}

	b := stringBuilderPool.Get().(*strings.Builder)
	b.Reset()
	b.WriteString("100 - (avg by (instance) (rate(node_cpu_seconds_total{mode='idle',instance='")
	b.WriteString(l0HostInstance)
	b.WriteString("'}[1m])) * 100)")
	query := b.String()
	stringBuilderPool.Put(b)
	return query
}

// queryPrometheusWithRetry queries Prometheus with retry logic
func (pl *Overcommit) queryPrometheusWithRetry(ctx context.Context, query string) (float64, error) {
	var lastErr error
	for attempt := 1; attempt <= PrometheusMaxRetries; attempt++ {
		value, err := pl.queryPrometheus(ctx, query)
		if err == nil {
			return value, nil
		}

		lastErr = err
		if attempt < PrometheusMaxRetries {
			select {
			case <-time.After(PrometheusRetryDelay * time.Duration(attempt)):
			case <-ctx.Done():
				return 0, ctx.Err()
			}
		}
	}

	return 0, fmt.Errorf("prometheus query failed after %d attempts: %w", PrometheusMaxRetries, lastErr)
}

// queryPrometheus executes a single Prometheus query
func (pl *Overcommit) queryPrometheus(ctx context.Context, query string) (float64, error) {
	queryCtx, cancel := context.WithTimeout(ctx, PrometheusQueryTimeout)
	defer cancel()

	promURL := fmt.Sprintf("%s/api/v1/query?query=%s", PrometheusURL, url.QueryEscape(query))
	req, err := http.NewRequestWithContext(queryCtx, http.MethodGet, promURL, nil)
	if err != nil {
		return 0, fmt.Errorf("failed to create request: %w", err)
	}

	resp, err := pl.httpClient.Do(req)
	if err != nil {
		return 0, fmt.Errorf("HTTP request failed: %w", err)
	}

	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return 0, fmt.Errorf("prometheus returned status %d: %s", resp.StatusCode, string(body))
	}

	var promResponse PrometheusResponse
	if err := json.NewDecoder(resp.Body).Decode(&promResponse); err != nil {
		return 0, fmt.Errorf("failed to parse JSON response: %w", err)
	}

	if promResponse.Status != "success" {
		return 0, fmt.Errorf("prometheus query failed with status: %s", promResponse.Status)
	}

	if len(promResponse.Data.Result) == 0 {
		return 0, fmt.Errorf("no data returned from prometheus")
	}

	valueInterface := promResponse.Data.Result[0].Value
	if len(valueInterface) < 2 {
		return 0, fmt.Errorf("invalid value format in prometheus response")
	}

	valueStr, ok := valueInterface[1].(string)
	if !ok {
		return 0, fmt.Errorf("value is not a string")
	}

	value, err := strconv.ParseFloat(valueStr, 64)
	if err != nil {
		return 0, fmt.Errorf("failed to parse value: %w", err)
	}

	return value, nil
}
