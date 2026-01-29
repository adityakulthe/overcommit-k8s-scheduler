package overcommit

import (
	"math"
)

const (
	// Scoring weights - Performance Mode
	PerformanceHeadroomWeight    = 0.65
	PerformanceLowUtilWeight     = 0.30
	PerformanceLowPodCountWeight = 0.05

	// Scoring weights - Cost-Efficiency Mode
	CostEfficiencyPackingWeight    = 0.70
	CostEfficiencyHotPenaltyWeight = 0.30

	// Risk thresholds
	HotNodeThreshold     = 85.0
	HighRiskThreshold    = 5.0
	ExtremeRiskThreshold = 8.0

	// L0 Hypervisor thresholds for IBM Z
	L0HypervisorCPUThreshold = 80.0 // Penalty if L0 host (t42lp41) > 80% CPU
	L0ThrottlingPenalty      = 40.0 // Base penalty for throttled hosts
)

// NodeMetrics contains node-level metrics
type NodeMetrics struct {
	CPUUtilization  float64
	AllocatableCPU  float64
	RequestedCPU    float64
	PodCount        float64
	L0HypervisorCPU float64 // t42lp41 CPU for zVM nodes
}

// calculateCombinedConfiguration merges pod and node config
func calculateCombinedConfiguration(podConfig, nodeConfig OvercommitConfig) OvercommitConfig {
	podRisk := 1.0 / podConfig.PodCPURatio
	nodeRisk := 1.0

	// Apply node risk for virtualized nodes (KVM or zVM)
	if isVirtualizedNode(nodeConfig.NodeType) {
		nodeRisk = nodeConfig.NodeOvercommitRatio
	}

	return OvercommitConfig{
		OvercommitClass:     podConfig.OvercommitClass,
		PodCPURatio:         podConfig.PodCPURatio,
		PodMemoryRatio:      podConfig.PodMemoryRatio,
		SchedulingMode:      podConfig.SchedulingMode,
		NodeType:            nodeConfig.NodeType,
		NodeOvercommitRatio: nodeConfig.NodeOvercommitRatio,
		CombinedRisk:        podRisk * nodeRisk,
		L0HypervisorHost:    nodeConfig.L0HypervisorHost,
	}
}

// calculateEffectiveCapacity adjusts node capacity based on overcommit
// For zVM nodes: reduces capacity in performance mode to account for LPAR contention
func calculateEffectiveCapacity(allocatableCPU float64, config OvercommitConfig) float64 {
	capacity := allocatableCPU

	// Apply penalty for virtualized nodes (KVM or zVM) in performance mode
	isVirtualized := isVirtualizedNode(config.NodeType)

	if config.SchedulingMode == ModePerformance &&
		isVirtualized &&
		config.NodeOvercommitRatio > 1.0 {
		// Reduce effective capacity by overcommit ratio
		capacity /= config.NodeOvercommitRatio
	}

	// Additional penalty for low pod CPU ratios on virtualized nodes
	if isVirtualized && config.PodCPURatio < 0.5 {
		capacity /= 1.0 + (0.5 - config.PodCPURatio)
	}

	return capacity
}

// calculatePerformanceScore calculates score for performance mode
// Higher scores for nodes with:
// - More free CPU headroom
// - Lower CPU utilization
// - Fewer pods
func calculatePerformanceScore(metrics NodeMetrics, effectiveCapacity float64) float64 {
	freeCPU := math.Max(0, effectiveCapacity-metrics.RequestedCPU)
	headroomScore := (freeCPU / effectiveCapacity) * 100.0
	lowUtilScore := math.Max(0, 100.0-metrics.CPUUtilization)
	podCountScore := math.Max(0, ((100.0-metrics.PodCount)/100.0)*100.0)

	return (PerformanceHeadroomWeight * headroomScore) +
		(PerformanceLowUtilWeight * lowUtilScore) +
		(PerformanceLowPodCountWeight * podCountScore)
}

// calculateCostEfficiencyScore calculates score for cost-efficiency mode
// Higher scores for nodes with:
// - Higher packing density (more pods)
// - Avoiding hot nodes (>85% CPU)
func calculateCostEfficiencyScore(metrics NodeMetrics, effectiveCapacity float64) float64 {
	packingScore := math.Min(100.0, (metrics.RequestedCPU/effectiveCapacity)*100.0)
	hotPenalty := 0.0
	if metrics.CPUUtilization > HotNodeThreshold {
		hotPenalty = math.Min(100.0,
			((metrics.CPUUtilization-HotNodeThreshold)/(100.0-HotNodeThreshold))*100.0)
	}

	return math.Max(0, (CostEfficiencyPackingWeight*packingScore)-(CostEfficiencyHotPenaltyWeight*hotPenalty))
}

// applyRiskPenalties applies penalties based on combined pod + node risk
func applyRiskPenalties(score float64, config OvercommitConfig) float64 {
	// Extreme risk penalty (risk > 8.0)
	if config.CombinedRisk > ExtremeRiskThreshold {
		score -= (config.CombinedRisk - ExtremeRiskThreshold) * 20.0
	}

	// High risk penalty for virtualized nodes in performance mode (risk > 5.0)
	if config.CombinedRisk > HighRiskThreshold &&
		isVirtualizedNode(config.NodeType) &&
		config.SchedulingMode == ModePerformance {
		score -= (config.CombinedRisk - HighRiskThreshold) * 10.0
	}

	// Medium risk penalty in performance mode (risk > 3.0)
	if config.CombinedRisk > 3.0 && config.SchedulingMode == ModePerformance {
		score -= (config.CombinedRisk - 3.0) * 5.0
	}

	return score
}

// applyL0ThrottlingPenalty applies penalties when L0 hypervisor is saturated
// For IBM Z zVM: penalizes if LPAR t42lp41 CPU is high
func applyL0ThrottlingPenalty(score float64, metrics NodeMetrics, config OvercommitConfig) float64 {
	// Only apply to virtualized nodes (KVM or zVM) with L0 host configured
	if !isVirtualizedNode(config.NodeType) || config.L0HypervisorHost == "" {
		return score
	}

	// If L0 hypervisor CPU is above threshold, apply aggressive penalty
	// Example: t42lp41 at 90% CPU → 20% penalty (2x the 10% excess)
	if metrics.L0HypervisorCPU > L0HypervisorCPUThreshold {
		excessCPU := metrics.L0HypervisorCPU - L0HypervisorCPUThreshold
		// Aggressive penalty: 2x the excess percentage
		penalty := excessCPU * 2.0
		score -= penalty
	}

	return score
}

// normalizeScore clamps score to 0-100 range
func normalizeScore(score float64) int64 {
	normalized := int64(math.Round(score))
	if normalized < 0 {
		return 0
	}

	if normalized > 100 {
		return 100
	}

	return normalized
}
