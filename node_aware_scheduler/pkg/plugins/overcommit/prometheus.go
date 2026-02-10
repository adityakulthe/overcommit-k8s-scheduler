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

	"k8s.io/klog/v2"
)

const (
	// Prometheus config
	PrometheusMaxRetries   = 3
	PrometheusRetryDelay   = 2 * time.Second
	PrometheusQueryTimeout = 10 * time.Second
	PrometheusURL          = "http://prometheus.monitoring.svc:9090" // KEPT ORIGINAL
)

var (
	// Pool for string builders to reduce allocations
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
func (pl *Overcommit) queryNodeMetrics(ctx context.Context, nodeName string, nodeType string, l0Host string) (NodeMetrics, error) {
	var metrics NodeMetrics
	var wg sync.WaitGroup

	// Log query start
	klog.V(5).InfoS("Querying node metrics from Prometheus",
		"node", nodeName,
		"nodeType", nodeType,
		"l0Host", l0Host,
		"prometheusURL", PrometheusURL)

	// Determine number of queries
	numQueries := 4
	if l0Host != "" {
		numQueries = 5
	}

	errs := make([]error, numQueries)
	wg.Add(numQueries)

	// Query 1: CPU Utilization
	go func() {
		defer wg.Done()
		query := buildCPUUtilizationQuery(nodeName, nodeType)
		klog.V(6).InfoS("Querying CPU utilization",
			"node", nodeName,
			"nodeType", nodeType,
			"query", query)
		metrics.CPUUtilization, errs[0] = pl.queryPrometheusWithRetry(ctx, query)
	}()

	// Query 2: Pod Count
	go func() {
		defer wg.Done()
		query := buildPodCountQuery(nodeName)
		klog.V(6).InfoS("Querying pod count",
			"node", nodeName,
			"query", query)
		metrics.PodCount, errs[1] = pl.queryPrometheusWithRetry(ctx, query)
	}()

	// Query 3: Allocatable CPU
	go func() {
		defer wg.Done()
		query := buildAllocatableCPUQuery(nodeName)
		klog.V(6).InfoS("Querying allocatable CPU",
			"node", nodeName,
			"query", query)
		metrics.AllocatableCPU, errs[2] = pl.queryPrometheusWithRetry(ctx, query)
	}()

	// Query 4: Requested CPU
	go func() {
		defer wg.Done()
		query := buildRequestedCPUQuery(nodeName)
		klog.V(6).InfoS("Querying requested CPU",
			"node", nodeName,
			"query", query)
		metrics.RequestedCPU, errs[3] = pl.queryPrometheusWithRetry(ctx, query)
	}()

	// Query 5: L0 Hypervisor CPU (optional)
	if l0Host != "" {
		go func() {
			defer wg.Done()
			query := buildL0HypervisorCPUQuery(l0Host)
			if query != "" {
				klog.V(6).InfoS("Querying L0 hypervisor CPU",
					"node", nodeName,
					"l0Host", l0Host,
					"query", query)
				metrics.L0HypervisorCPU, errs[4] = pl.queryPrometheusWithRetry(ctx, query)
			}
		}()
	}

	// Wait for all queries to complete
	wg.Wait()

	// Check for critical errors
	if errs[0] != nil {
		klog.ErrorS(errs[0], "Failed to query CPU utilization", "node", nodeName)
		return metrics, fmt.Errorf("failed to query CPU utilization: %w", errs[0])
	}

	if errs[2] != nil {
		klog.ErrorS(errs[2], "Failed to query allocatable CPU", "node", nodeName)
		return metrics, fmt.Errorf("failed to query allocatable CPU: %w", errs[2])
	}

	// Pod count and requested CPU are non-fatal (will be 0 if query fails)
	if errs[1] != nil {
		klog.V(4).InfoS("Failed to query pod count (non-fatal)",
			"node", nodeName,
			"error", errs[1])
		metrics.PodCount = 0
	}

	if errs[3] != nil {
		klog.V(4).InfoS("Failed to query requested CPU (non-fatal)",
			"node", nodeName,
			"error", errs[3])
		metrics.RequestedCPU = 0
	}

	// L0 query errors are non-fatal - just continue without it
	if numQueries == 5 && errs[4] != nil {
		klog.V(4).InfoS("L0 hypervisor metrics not available",
			"node", nodeName,
			"l0Host", l0Host,
			"error", errs[4])
		metrics.L0HypervisorCPU = 0
	}

	// Log successful metric retrieval
	klog.V(5).InfoS("Successfully retrieved node metrics",
		"node", nodeName,
		"nodeType", nodeType,
		"cpuUtilization", fmt.Sprintf("%.2f%%", metrics.CPUUtilization),
		"allocatableCPU", fmt.Sprintf("%.2f", metrics.AllocatableCPU),
		"requestedCPU", fmt.Sprintf("%.2f", metrics.RequestedCPU),
		"podCount", fmt.Sprintf("%.0f", metrics.PodCount),
		"l0HypervisorCPU", fmt.Sprintf("%.2f%%", metrics.L0HypervisorCPU))

	return metrics, nil
}

// Query builders using sync.Pool for efficiency
func buildCPUUtilizationQuery(nodeName string, nodeType string) string {
	b := stringBuilderPool.Get().(*strings.Builder)
	b.Reset()

	// Use hyptop for KVM/ZVM nodes, regular node metrics for baremetal
	if nodeType == NodeTypeKVM || nodeType == NodeTypeZVM {
		b.WriteString("hyptop_lpar_cpu_utilization{node=~'(?i:(")
		b.WriteString(nodeName)
		b.WriteString("))'}")

		klog.V(6).InfoS("Using hyptop query for virtualized node",
			"node", nodeName,
			"nodeType", nodeType)
	} else {
		// Baremetal: use regular node metrics
		b.WriteString("100 - (avg by (instance) (irate(node_cpu_seconds_total{mode='idle'}[1m])) * 100) * on(instance) group_left(nodename) node_uname_info{nodename=~'(?i:(")
		b.WriteString(nodeName)
		b.WriteString("))'}")

		klog.V(6).InfoS("Using regular node metrics for baremetal",
			"node", nodeName,
			"nodeType", nodeType)
	}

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

// buildL0HypervisorCPUQuery builds query for L0 hypervisor host CPU usage using hyptop
func buildL0HypervisorCPUQuery(l0HostInstance string) string {
	if l0HostInstance == "" {
		return ""
	}

	b := stringBuilderPool.Get().(*strings.Builder)
	b.Reset()

	// Query hyptop LPAR CPU utilization directly
	b.WriteString("hyptop_lpar_cpu_utilization{lpar=\"")
	b.WriteString(l0HostInstance) // e.g., "T42LP41"
	b.WriteString("\"}")

	query := b.String()
	stringBuilderPool.Put(b)

	klog.V(6).InfoS("Built L0 hypervisor query",
		"l0Host", l0HostInstance,
		"query", query)

	return query
}

// queryPrometheusWithRetry queries Prometheus with retry logic
func (pl *Overcommit) queryPrometheusWithRetry(ctx context.Context, query string) (float64, error) {
	var lastErr error
	for attempt := 1; attempt <= PrometheusMaxRetries; attempt++ {
		value, err := pl.queryPrometheus(ctx, query)
		if err == nil {
			// Log successful query at v=6
			klog.V(6).InfoS("Prometheus query succeeded",
				"attempt", attempt,
				"value", fmt.Sprintf("%.4f", value))
			return value, nil
		}

		lastErr = err

		// Log retry attempt
		if attempt < PrometheusMaxRetries {
			retryDelay := PrometheusRetryDelay * time.Duration(attempt)
			klog.V(5).InfoS("Prometheus query failed, retrying",
				"attempt", attempt,
				"maxRetries", PrometheusMaxRetries,
				"retryDelay", retryDelay,
				"error", err)
			select {
			case <-time.After(retryDelay):
				// Continue to next retry
			case <-ctx.Done():
				klog.V(4).InfoS("Context cancelled during retry wait",
					"attempt", attempt,
					"error", ctx.Err())
				return 0, ctx.Err()
			}
		}
	}

	// All retries exhausted
	klog.V(4).ErrorS(lastErr, "Prometheus query failed after all retries",
		"attempts", PrometheusMaxRetries,
		"query", query)
	return 0, fmt.Errorf("prometheus query failed after %d attempts: %w", PrometheusMaxRetries, lastErr)
}

// queryPrometheus executes a single Prometheus query
func (pl *Overcommit) queryPrometheus(ctx context.Context, query string) (float64, error) {
	queryCtx, cancel := context.WithTimeout(ctx, PrometheusQueryTimeout)
	defer cancel()

	// Build Prometheus URL
	promURL := fmt.Sprintf("%s/api/v1/query?query=%s", PrometheusURL, url.QueryEscape(query))

	klog.V(6).InfoS("Executing Prometheus query",
		"prometheusURL", PrometheusURL,
		"query", query,
		"timeout", PrometheusQueryTimeout)

	// Create HTTP request
	req, err := http.NewRequestWithContext(queryCtx, http.MethodGet, promURL, nil)
	if err != nil {
		klog.V(4).ErrorS(err, "Failed to create Prometheus request",
			"prometheusURL", PrometheusURL)
		return 0, fmt.Errorf("failed to create request: %w", err)
	}

	// Execute HTTP request
	resp, err := pl.httpClient.Do(req)
	if err != nil {
		klog.V(4).ErrorS(err, "Prometheus HTTP request failed",
			"prometheusURL", PrometheusURL,
			"query", query)
		return 0, fmt.Errorf("HTTP request failed: %w", err)
	}

	defer resp.Body.Close()

	// Check HTTP status code
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		klog.V(4).InfoS("Prometheus returned non-200 status",
			"prometheusURL", PrometheusURL,
			"statusCode", resp.StatusCode,
			"responseBody", string(body),
			"query", query)
		return 0, fmt.Errorf("prometheus returned status %d: %s", resp.StatusCode, string(body))
	}

	// Parse JSON response
	var promResponse PrometheusResponse
	if err := json.NewDecoder(resp.Body).Decode(&promResponse); err != nil {
		klog.V(4).ErrorS(err, "Failed to parse Prometheus JSON response",
			"prometheusURL", PrometheusURL)
		return 0, fmt.Errorf("failed to parse JSON response: %w", err)
	}

	// Check Prometheus query status
	if promResponse.Status != "success" {
		klog.V(4).InfoS("Prometheus query failed",
			"prometheusURL", PrometheusURL,
			"status", promResponse.Status,
			"query", query)
		return 0, fmt.Errorf("prometheus query failed with status: %s", promResponse.Status)
	}

	// Check if data was returned
	if len(promResponse.Data.Result) == 0 {
		klog.V(5).InfoS("No data returned from Prometheus query",
			"prometheusURL", PrometheusURL,
			"query", query)
		return 0, fmt.Errorf("no data returned from prometheus")
	}

	// Extract value from first result
	valueInterface := promResponse.Data.Result[0].Value
	if len(valueInterface) < 2 {
		klog.V(4).InfoS("Invalid value format in Prometheus response",
			"prometheusURL", PrometheusURL,
			"valueLength", len(valueInterface))
		return 0, fmt.Errorf("invalid value format in prometheus response")
	}

	// Convert value to string
	valueStr, ok := valueInterface[1].(string)
	if !ok {
		klog.V(4).InfoS("Prometheus value is not a string",
			"prometheusURL", PrometheusURL,
			"valueType", fmt.Sprintf("%T", valueInterface[1]))
		return 0, fmt.Errorf("value is not a string")
	}

	// Parse string to float64
	value, err := strconv.ParseFloat(valueStr, 64)
	if err != nil {
		klog.V(4).ErrorS(err, "Failed to parse Prometheus value",
			"prometheusURL", PrometheusURL,
			"valueStr", valueStr)
		return 0, fmt.Errorf("failed to parse value: %w", err)
	}

	// Log parsed value at v=6
	klog.V(6).InfoS("Parsed Prometheus value",
		"query", query,
		"value", fmt.Sprintf("%.4f", value))

	return value, nil
}
