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

	// L0 Hypervisor thresholds
	L0HypervisorCPUThreshold = 80.0 // Penalty if L0 host > 80% CPU
	L0ThrottlingPenalty      = 40.0 // Base penalty for throttled hosts
)

// NodeMetrics contains node-level metrics from Prometheus
type NodeMetrics struct {
	CPUUtilization  float64 // Current CPU usage percentage (0-100)
	AllocatableCPU  float64 // Total allocatable CPU cores
	RequestedCPU    float64 // Total requested CPU cores
	PodCount        float64 // Number of pods on the node
	L0HypervisorCPU float64 // L0 hypervisor host CPU usage (0-100)
}

// calculateCombinedConfiguration merges pod and node config
func calculateCombinedConfiguration(podConfig, nodeConfig OvercommitConfig) OvercommitConfig {
	// Calculate pod-level risk (inverse of CPU ratio)
	podRisk := 1.0 / podConfig.PodCPURatio

	// Calculate node-level risk
	nodeRisk := 1.0
	if nodeConfig.NodeType == NodeTypeKVM {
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
func calculateEffectiveCapacity(allocatableCPU float64, config OvercommitConfig) float64 {
	capacity := allocatableCPU

	// In performance mode, reduce effective capacity on overcommitted KVM nodes
	if config.SchedulingMode == ModePerformance &&
		config.NodeType == NodeTypeKVM &&
		config.NodeOvercommitRatio > 1.0 {
		capacity /= config.NodeOvercommitRatio
	}

	// Further reduce capacity for high-risk pod configs on KVM
	if config.NodeType == NodeTypeKVM && config.PodCPURatio < 0.5 {
		capacity /= 1.0 + (0.5 - config.PodCPURatio)
	}

	return capacity
}

// calculatePerformanceScore calculates score for performance mode
// Higher score = better performance (more headroom, lower utilization)
func calculatePerformanceScore(metrics *NodeMetrics, effectiveCapacity float64) float64 {
	// Calculate free CPU headroom
	freeCPU := math.Max(0, effectiveCapacity-metrics.RequestedCPU)
	headroomScore := (freeCPU / effectiveCapacity) * 100.0

	// Lower CPU utilization is better
	lowUtilScore := math.Max(0, 100.0-metrics.CPUUtilization)

	// Fewer pods is better (less noisy neighbors)
	podCountScore := math.Max(0, ((100.0-metrics.PodCount)/100.0)*100.0)

	return (PerformanceHeadroomWeight * headroomScore) +
		(PerformanceLowUtilWeight * lowUtilScore) +
		(PerformanceLowPodCountWeight * podCountScore)
}

// calculateCostEfficiencyScore calculates score for cost-efficiency mode
// Higher score = better packing (higher utilization without being too hot)
func calculateCostEfficiencyScore(metrics *NodeMetrics, effectiveCapacity float64) float64 {
	// Higher packing is better (up to 100%)
	packingScore := math.Min(100.0, (metrics.RequestedCPU/effectiveCapacity)*100.0)

	// Apply penalty if node is too hot
	hotPenalty := 0.0
	if metrics.CPUUtilization > HotNodeThreshold {
		hotPenalty = math.Min(100.0,
			((metrics.CPUUtilization-HotNodeThreshold)/(100.0-HotNodeThreshold))*100.0)
	}

	return math.Max(0, (CostEfficiencyPackingWeight*packingScore)-(CostEfficiencyHotPenaltyWeight*hotPenalty))
}

// applyRiskPenalties applies penalties based on combined risk
func applyRiskPenalties(score float64, config OvercommitConfig) float64 {
	// Extreme risk penalty (very aggressive overcommit)
	if config.CombinedRisk > ExtremeRiskThreshold {
		score -= (config.CombinedRisk - ExtremeRiskThreshold) * 20.0
	}

	// High risk penalty for performance mode on KVM
	if config.CombinedRisk > HighRiskThreshold &&
		config.NodeType == NodeTypeKVM &&
		config.SchedulingMode == ModePerformance {
		score -= (config.CombinedRisk - HighRiskThreshold) * 10.0
	}

	// Moderate risk penalty for performance mode
	if config.CombinedRisk > 3.0 && config.SchedulingMode == ModePerformance {
		score -= (config.CombinedRisk - 3.0) * 5.0
	}

	return score
}

// applyL0ThrottlingPenalty applies penalties when L0 hypervisor is saturated
func applyL0ThrottlingPenalty(score float64, metrics *NodeMetrics, config OvercommitConfig) float64 {
	// Only apply to KVM nodes with L0 host configured
	if config.NodeType != NodeTypeKVM || config.L0HypervisorHost == "" {
		return score
	}

	// If L0 hypervisor CPU is above threshold, apply aggressive penalty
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
