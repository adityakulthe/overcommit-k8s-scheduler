package overcommit

import (
	"context"
	"crypto/tls"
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
	fmt.Printf("🎯 Overcommit plugin scoring pod %s on node %s\n", pod.Name, nodeName)

	// Detect pod-level configuration from labels
	podConfig := pl.detectPodConfiguration(ctx, pod)

	// Get node information
	nodeInfo, err := pl.handle.SnapshotSharedLister().NodeInfos().Get(nodeName)
	if err != nil {
		return 0, framework.NewStatus(framework.Error, fmt.Sprintf("failed to get node info: %v", err))
	}

	node := nodeInfo.Node()
	if node == nil {
		return 0, framework.NewStatus(framework.Error, "node not found")
	}

	// Detect node-level configuration (baremetal, KVM, zVM)
	nodeConfig := detectNodeConfiguration(node)

	// Combine pod and node configurations
	combinedConfig := calculateCombinedConfiguration(podConfig, nodeConfig)

	// Query node metrics from Prometheus
	// For zVM nodes, also query L0 hypervisor (t42lp41) CPU
	metrics, err := pl.queryNodeMetrics(ctx, nodeName, combinedConfig.L0HypervisorHost)
	if err != nil {
		// Non-fatal: return neutral score if metrics unavailable
		fmt.Printf("⚠️ Failed to query metrics for node %s: %v\n", nodeName, err)
		return 0, nil
	}

	// Calculate effective capacity considering overcommit ratios
	effectiveCapacity := calculateEffectiveCapacity(metrics.AllocatableCPU, combinedConfig)

	// Calculate base score based on scheduling mode
	var score float64
	if combinedConfig.SchedulingMode == ModePerformance {
		// Performance mode: prefer low utilization, high headroom
		score = calculatePerformanceScore(metrics, effectiveCapacity)
	} else {
		// Cost-efficiency mode: prefer high packing, avoid hot nodes
		score = calculateCostEfficiencyScore(metrics, effectiveCapacity)
	}

	// Apply penalties based on combined risk (pod + node)
	score = applyRiskPenalties(score, combinedConfig)

	// Apply L0 hypervisor throttling penalty
	// For zVM nodes: penalize if LPAR t42lp41 CPU is high
	score = applyL0ThrottlingPenalty(score, metrics, combinedConfig)

	finalScore := normalizeScore(score)
	fmt.Printf("✅ Node %s final score: %d (CPU: %.1f%%, Mode: %s)\n", nodeName, finalScore, metrics.CPUUtilization, combinedConfig.SchedulingMode)

	return finalScore, nil
}

// NormalizeScore normalizes scores across all nodes (0-100 range)
func (pl *Overcommit) NormalizeScore(ctx context.Context, state *framework.CycleState, pod *v1.Pod, scores framework.NodeScoreList) *framework.Status {
	if len(scores) == 0 {
		return nil
	}

	// Find min and max scores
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

	// Normalize to framework.MaxNodeScore (100)
	for i := range scores {
		scores[i].Score = (scores[i].Score - lowest) * framework.MaxNodeScore / (highest - lowest)
	}

	fmt.Printf("📊 Normalized scores for pod %s: ", pod.Name)
	for _, s := range scores {
		fmt.Printf("%s=%d ", s.Name, s.Score)
	}
	fmt.Printf("\n")

	return nil
}

// ScoreExtensions returns the score extensions interface
func (pl *Overcommit) ScoreExtensions() framework.ScoreExtensions {
	return pl
}

// New creates a new instance of the Overcommit plugin
func New(_ runtime.Object, h framework.Handle) (framework.Plugin, error) {
	fmt.Println("🚀 Initializing Overcommit scheduler plugin...")

	// Get in-cluster Kubernetes config
	config, err := rest.InClusterConfig()
	if err != nil {
		return nil, fmt.Errorf("failed to get in-cluster config: %w", err)
	}

	// Increase QPS for high-throughput scheduling
	config.QPS = 50
	config.Burst = 100

	// Create dynamic client for CRD access
	dynamicClient, err := dynamic.NewForConfig(config)
	if err != nil {
		return nil, fmt.Errorf("failed to create dynamic client: %w", err)
	}

	// Create HTTP client for Prometheus queries with TLS skip
	httpClient := &http.Client{
		Timeout: 30 * time.Second,
		Transport: &http.Transport{
			MaxIdleConns:        MaxIdleConns,
			MaxIdleConnsPerHost: MaxIdleConnsPerHost,
			IdleConnTimeout:     IdleConnTimeout,
			DisableKeepAlives:   false,
			TLSClientConfig: &tls.Config{
				InsecureSkipVerify: true, // Skip TLS verification for internal cluster services
			},
		},
	}

	// Initialize plugin
	plugin := &Overcommit{
		handle:        h,
		dynamicClient: dynamicClient,
		cache:         &classCache{classes: make(map[string]OvercommitClassSpec)},
		httpClient:    httpClient,
	}

	// Pre-load OvercommitClass CRDs into cache
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = plugin.loadOvercommitClassesFromCRD(ctx)

	fmt.Println("✅ Overcommit plugin initialized successfully!")
	return plugin, nil
}
