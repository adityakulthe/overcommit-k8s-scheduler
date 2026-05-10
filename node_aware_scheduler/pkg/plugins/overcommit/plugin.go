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
	"k8s.io/klog/v2"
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
	// Log pod scheduling attempt
	klog.V(3).InfoS("Scoring node for pod",
		"pod", klog.KObj(pod),
		"node", nodeName)

	// Detect pod configuration from labels
	podConfig := pl.detectPodConfiguration(ctx, pod)

	// Log detected pod configuration
	klog.V(4).InfoS("Detected pod configuration",
		"pod", klog.KObj(pod),
		"overcommitClass", podConfig.OvercommitClass,
		"schedulingMode", podConfig.SchedulingMode,
		"podCPURatio", fmt.Sprintf("%.2f", podConfig.PodCPURatio),
		"podMemoryRatio", fmt.Sprintf("%.2f", podConfig.PodMemoryRatio))

	// Get node info from scheduler
	nodeInfo, err := pl.handle.SnapshotSharedLister().NodeInfos().Get(nodeName)
	if err != nil {
		klog.ErrorS(err, "Failed to get node info", "node", nodeName, "pod", klog.KObj(pod))
		return 0, framework.NewStatus(framework.Error, fmt.Sprintf("failed to get node info: %v", err))
	}

	node := nodeInfo.Node()
	if node == nil {
		klog.ErrorS(nil, "Node not found", "node", nodeName, "pod", klog.KObj(pod))
		return 0, framework.NewStatus(framework.Error, "node not found")
	}

	// Detect node configuration from labels
	nodeConfig := detectNodeConfiguration(node)

	// Log detected node configuration
	klog.V(4).InfoS("Detected node configuration",
		"node", nodeName,
		"nodeType", nodeConfig.NodeType,
		"nodeOvercommitRatio", fmt.Sprintf("%.2f", nodeConfig.NodeOvercommitRatio),
		"l0HypervisorHost", nodeConfig.L0HypervisorHost)

	// Calculate combined configuration
	combinedConfig := calculateCombinedConfiguration(podConfig, nodeConfig)

	// Log combined configuration
	klog.V(4).InfoS("Combined configuration",
		"pod", klog.KObj(pod),
		"node", nodeName,
		"combinedRisk", fmt.Sprintf("%.2f", combinedConfig.CombinedRisk),
		"schedulingMode", combinedConfig.SchedulingMode,
		"nodeType", combinedConfig.NodeType)

	// Query Prometheus for node metrics - CHANGED: Added nodeConfig.NodeType parameter
	metrics, err := pl.queryNodeMetrics(ctx, nodeName, nodeConfig.NodeType, combinedConfig.L0HypervisorHost)
	if err != nil {
		// Log Prometheus query failure (non-fatal, return neutral score)
		klog.V(3).InfoS("Failed to query node metrics, returning neutral score",
			"pod", klog.KObj(pod),
			"node", nodeName,
			"error", err)
		return 0, nil
	}

	// Log retrieved metrics
	klog.V(4).InfoS("Retrieved node metrics",
		"pod", klog.KObj(pod),
		"node", nodeName,
		"cpuUtilization", fmt.Sprintf("%.2f%%", metrics.CPUUtilization),
		"allocatableCPU", fmt.Sprintf("%.2f", metrics.AllocatableCPU),
		"requestedCPU", fmt.Sprintf("%.2f", metrics.RequestedCPU),
		"podCount", fmt.Sprintf("%.0f", metrics.PodCount),
		"l0HypervisorCPU", fmt.Sprintf("%.2f%%", metrics.L0HypervisorCPU))

	// Calculate effective capacity based on overcommit
	effectiveCapacity := calculateEffectiveCapacity(metrics.AllocatableCPU, combinedConfig)

	// Log effective capacity
	klog.V(4).InfoS("Calculated effective capacity",
		"pod", klog.KObj(pod),
		"node", nodeName,
		"effectiveCapacity", fmt.Sprintf("%.2f", effectiveCapacity),
		"originalAllocatable", fmt.Sprintf("%.2f", metrics.AllocatableCPU),
		"adjustmentRatio", fmt.Sprintf("%.2f", effectiveCapacity/metrics.AllocatableCPU))

	// Calculate score based on scheduling mode
	var score float64
	if combinedConfig.SchedulingMode == ModePerformance {
		score = calculatePerformanceScore(metrics, effectiveCapacity, combinedConfig)
		// Log performance score calculation
		klog.V(4).InfoS("Calculated performance score",
			"pod", klog.KObj(pod),
			"node", nodeName,
			"rawScore", fmt.Sprintf("%.2f", score),
			"mode", "performance")
	} else {
		score = calculateCostEfficiencyScore(metrics, effectiveCapacity)
		// Log cost-efficiency score calculation
		klog.V(4).InfoS("Calculated cost-efficiency score",
			"pod", klog.KObj(pod),
			"node", nodeName,
			"rawScore", fmt.Sprintf("%.2f", score),
			"mode", "cost-efficiency")
	}

	// Apply penalties
	scoreBeforePenalties := score
	score = applyRiskPenalties(score, combinedConfig)
	score = applyL0ThrottlingPenalty(score, metrics, combinedConfig)

	// Log penalties if applied
	if scoreBeforePenalties != score {
		klog.V(4).InfoS("Applied penalties",
			"pod", klog.KObj(pod),
			"node", nodeName,
			"scoreBeforePenalties", fmt.Sprintf("%.2f", scoreBeforePenalties),
			"scoreAfterPenalties", fmt.Sprintf("%.2f", score),
			"totalPenalty", fmt.Sprintf("%.2f", scoreBeforePenalties-score))
	}

	// Normalize score to 0-100 range
	finalScore := normalizeScore(score)

	// Log final score (MOST IMPORTANT - always at v=3)
	klog.V(3).InfoS("Overcommit plugin scored node",
		"pod", klog.KObj(pod),
		"node", nodeName,
		"finalScore", finalScore,
		"mode", combinedConfig.SchedulingMode,
		"class", combinedConfig.OvercommitClass,
		"cpuUtil", fmt.Sprintf("%.1f%%", metrics.CPUUtilization),
		"freeCPU", fmt.Sprintf("%.2f", effectiveCapacity-metrics.RequestedCPU))

	return finalScore, nil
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

	// Prevent division by zero
	if highest == lowest {
		lowest--
	}

	// Log normalization range
	klog.V(4).InfoS("Normalizing scores",
		"pod", klog.KObj(pod),
		"numNodes", len(scores),
		"lowestScore", lowest,
		"highestScore", highest)

	// Normalize all scores to 0-100 range
	for i := range scores {
		originalScore := scores[i].Score
		scores[i].Score = (scores[i].Score - lowest) * framework.MaxNodeScore / (highest - lowest)

		// Log individual node normalization at v=5
		klog.V(5).InfoS("Normalized node score",
			"pod", klog.KObj(pod),
			"node", scores[i].Name,
			"originalScore", originalScore,
			"normalizedScore", scores[i].Score)
	}

	// Log final normalized scores summary
	klog.V(3).InfoS("Score normalization complete",
		"pod", klog.KObj(pod),
		"evaluatedNodes", len(scores))

	return nil
}

// ScoreExtensions returns the score extensions
func (pl *Overcommit) ScoreExtensions() framework.ScoreExtensions {
	return pl
}

// New creates a new instance of the plugin
func New(_ runtime.Object, h framework.Handle) (framework.Plugin, error) {
	klog.InfoS("Initializing Overcommit scheduler plugin")

	// Get in-cluster Kubernetes config
	config, err := rest.InClusterConfig()
	if err != nil {
		klog.ErrorS(err, "Failed to get in-cluster config")
		return nil, fmt.Errorf("failed to get in-cluster config: %w", err)
	}

	// Increase QPS for better performance
	config.QPS = 50
	config.Burst = 100

	// Create dynamic client for CRD access
	dynamicClient, err := dynamic.NewForConfig(config)
	if err != nil {
		klog.ErrorS(err, "Failed to create dynamic client")
		return nil, fmt.Errorf("failed to create dynamic client: %w", err)
	}

	// Create HTTP client with connection pooling for Prometheus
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

	// Pre-load OvercommitClass CRDs
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := plugin.loadOvercommitClassesFromCRD(ctx); err != nil {
		klog.ErrorS(err, "Failed to pre-load OvercommitClass CRDs (will retry during scheduling)")
	} else {
		// Log loaded classes
		plugin.cache.mu.RLock()
		numClasses := len(plugin.cache.classes)
		plugin.cache.mu.RUnlock()

		klog.InfoS("Successfully loaded OvercommitClass CRDs",
			"numClasses", numClasses)

		// Log each loaded class at v=4
		plugin.cache.mu.RLock()
		for name, spec := range plugin.cache.classes {
			klog.V(4).InfoS("Loaded OvercommitClass",
				"name", name,
				"cpuRatio", fmt.Sprintf("%.2f", spec.CPURatio),
				"memoryRatio", fmt.Sprintf("%.2f", spec.MemoryRatio))
		}
		plugin.cache.mu.RUnlock()
	}

	klog.InfoS("Overcommit scheduler plugin initialized successfully",
		"prometheusURL", PrometheusURL)

	return plugin, nil
}
