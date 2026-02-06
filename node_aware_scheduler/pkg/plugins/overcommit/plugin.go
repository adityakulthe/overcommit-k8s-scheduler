package overcommit

import (
	"context"
	"fmt"
	"net/http"
	"time"

	v1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"
	"k8s.io/kubernetes/pkg/scheduler/framework"
)

const (
	Name = "Overcommit"
	// HTTP client config
	MaxIdleConns        = 100
	MaxIdleConnsPerHost = 20
	IdleConnTimeout     = 90 * time.Second
)

// Overcommit is the main plugin struct
type Overcommit struct {
	handle        framework.Handle
	dynamicClient dynamic.Interface
	cache         *classCache
	httpClient    *http.Client
}

var _ framework.ScorePlugin = &Overcommit{}

// Name returns the plugin name
func (pl *Overcommit) Name() string {
	return Name
}

// Score calculates the score for a pod on a node
func (pl *Overcommit) Score(ctx context.Context, state *framework.CycleState, pod *v1.Pod, nodeName string) (int64, *framework.Status) {
	// Detect pod configuration
	podConfig := pl.detectPodConfiguration(ctx, pod)

	// Get node info
	nodeInfo, err := pl.handle.SnapshotSharedLister().NodeInfos().Get(nodeName)
	if err != nil {
		return 0, framework.NewStatus(framework.Error, fmt.Sprintf("failed to get node info: %v", err))
	}

	node := nodeInfo.Node()
	if node == nil {
		return 0, framework.NewStatus(framework.Error, "node not found")
	}

	// Detect node configuration
	nodeConfig := detectNodeConfiguration(node)
	combinedConfig := calculateCombinedConfiguration(podConfig, nodeConfig)

	// Query Prometheus metrics (returns *NodeMetrics pointer)
	metrics, err := pl.queryNodeMetrics(ctx, nodeName, combinedConfig.L0HypervisorHost)
	if err != nil {
		// Silently return 0 score if metrics unavailable (don't block scheduling)
		return 0, nil
	}

	// Calculate effective capacity
	effectiveCapacity := calculateEffectiveCapacity(metrics.AllocatableCPU, combinedConfig)

	// Calculate base score based on scheduling mode
	var score float64
	if combinedConfig.SchedulingMode == ModePerformance {
		score = calculatePerformanceScore(metrics, effectiveCapacity)
	} else {
		score = calculateCostEfficiencyScore(metrics, effectiveCapacity)
	}

	// Apply penalties
	score = applyRiskPenalties(score, combinedConfig)
	score = applyL0ThrottlingPenalty(score, metrics, combinedConfig)

	return normalizeScore(score), nil
}

// NormalizeScore normalizes scores across all nodes
func (pl *Overcommit) NormalizeScore(ctx context.Context, state *framework.CycleState, pod *v1.Pod, scores framework.NodeScoreList) *framework.Status {
	if len(scores) == 0 {
		return nil
	}

	// Find highest and lowest scores
	highest, lowest := scores[0].Score, scores[0].Score
	for i := 1; i < len(scores); i++ {
		if scores[i].Score < lowest {
			lowest = scores[i].Score
		} else if scores[i].Score > highest {
			highest = scores[i].Score
		}
	}

	// Avoid division by zero
	if highest == lowest {
		lowest--
	}

	// Normalize to 0-100 range
	for i := range scores {
		scores[i].Score = (scores[i].Score - lowest) * framework.MaxNodeScore / (highest - lowest)
	}

	return nil
}

// ScoreExtensions returns the score extensions
func (pl *Overcommit) ScoreExtensions() framework.ScoreExtensions {
	return pl
}

// New creates a new instance of the plugin
func New(_ runtime.Object, h framework.Handle) (framework.Plugin, error) {
	// Create in-cluster config
	config, err := rest.InClusterConfig()
	if err != nil {
		return nil, fmt.Errorf("failed to get in-cluster config: %w", err)
	}

	// Increase QPS for better performance
	config.QPS = 50
	config.Burst = 100

	// Create dynamic client for CRD access
	dynamicClient, err := dynamic.NewForConfig(config)
	if err != nil {
		return nil, fmt.Errorf("failed to create dynamic client: %w", err)
	}

	// Create HTTP client for Prometheus queries
	httpClient := &http.Client{
		Timeout: 30 * time.Second,
		Transport: &http.Transport{
			MaxIdleConns:        MaxIdleConns,
			MaxIdleConnsPerHost: MaxIdleConnsPerHost,
			IdleConnTimeout:     IdleConnTimeout,
			DisableKeepAlives:   false,
		},
	}

	// Initialize plugin
	plugin := &Overcommit{
		handle:        h,
		dynamicClient: dynamicClient,
		cache:         &classCache{classes: make(map[string]OvercommitClassSpec)},
		httpClient:    httpClient,
	}

	// Pre-load overcommit classes from CRDs
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = plugin.loadOvercommitClassesFromCRD(ctx)

	return plugin, nil
}
