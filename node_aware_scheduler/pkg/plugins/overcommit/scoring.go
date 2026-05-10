package overcommit

import (
	"fmt"
	"math"

	"k8s.io/klog/v2"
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

	// Node type bonus for performance mode
	BaremetalPerformanceBonus = 15.0 // Bonus for baremetal nodes in performance mode
)

// NodeMetrics contains node-level metrics
type NodeMetrics struct {
	CPUUtilization  float64
	AllocatableCPU  float64
	RequestedCPU    float64
	PodCount        float64
	L0HypervisorCPU float64 // L0 hypervisor host CPU usage
}

// calculateCombinedConfiguration merges pod and node config
func calculateCombinedConfiguration(podConfig, nodeConfig OvercommitConfig) OvercommitConfig {
	// Calculate pod risk (inverse of CPU ratio)
	podRisk := 1.0 / podConfig.PodCPURatio

	// Calculate node risk (1.0 for baremetal, overcommit ratio for KVM)
	nodeRisk := 1.0
	if nodeConfig.NodeType == NodeTypeKVM {
		nodeRisk = nodeConfig.NodeOvercommitRatio
	}

	// Log risk calculation
	klog.V(5).InfoS("Calculating combined risk",
		"podCPURatio", fmt.Sprintf("%.2f", podConfig.PodCPURatio),
		"podRisk", fmt.Sprintf("%.2f", podRisk),
		"nodeType", nodeConfig.NodeType,
		"nodeOvercommitRatio", fmt.Sprintf("%.2f", nodeConfig.NodeOvercommitRatio),
		"nodeRisk", fmt.Sprintf("%.2f", nodeRisk),
		"combinedRisk", fmt.Sprintf("%.2f", podRisk*nodeRisk))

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

	// Adjust for KVM nodes with overcommit in performance mode
	if config.SchedulingMode == ModePerformance &&
		(config.NodeType == NodeTypeKVM || config.NodeType == NodeTypeZVM) &&
		config.NodeOvercommitRatio > 1.0 {
		originalCapacity := capacity
		capacity /= config.NodeOvercommitRatio
		klog.V(5).InfoS("Applied KVM overcommit adjustment",
			"nodeType", config.NodeType,
			"overcommitRatio", fmt.Sprintf("%.2f", config.NodeOvercommitRatio),
			"originalCapacity", fmt.Sprintf("%.2f", originalCapacity),
			"adjustedCapacity", fmt.Sprintf("%.2f", capacity))
	}

	// Additional adjustment for aggressive overcommit pods on KVM
	if config.NodeType == NodeTypeKVM && config.PodCPURatio < 0.5 {
		originalCapacity := capacity
		capacity /= 1.0 + (0.5 - config.PodCPURatio)
		klog.V(5).InfoS("Applied aggressive pod overcommit adjustment",
			"podCPURatio", fmt.Sprintf("%.2f", config.PodCPURatio),
			"originalCapacity", fmt.Sprintf("%.2f", originalCapacity),
			"adjustedCapacity", fmt.Sprintf("%.2f", capacity))
	}

	return capacity
}

// calculatePerformanceScore calculates score for performance mode
func calculatePerformanceScore(metrics NodeMetrics, effectiveCapacity float64, config OvercommitConfig) float64 {
	// Calculate free CPU headroom
	freeCPU := math.Max(0, effectiveCapacity-metrics.RequestedCPU)
	headroomScore := (freeCPU / effectiveCapacity) * 100.0

	// Calculate low utilization score (prefer nodes with lower current CPU usage)
	lowUtilScore := math.Max(0, 100.0-metrics.CPUUtilization)

	// Calculate pod count score (prefer nodes with fewer pods)
	podCountScore := math.Max(0, ((100.0-metrics.PodCount)/100.0)*100.0)

	// Calculate weighted total
	totalScore := (PerformanceHeadroomWeight * headroomScore) +
		(PerformanceLowUtilWeight * lowUtilScore) +
		(PerformanceLowPodCountWeight * podCountScore)

	// Baremetal bonus: give baremetal nodes an advantage in performance mode
	nodeTypeBonus := 0.0
	if config.NodeType == NodeTypeBaremetal {
		nodeTypeBonus = BaremetalPerformanceBonus
		klog.V(5).InfoS("Applied baremetal performance bonus",
			"node_type", config.NodeType,
			"bonus", fmt.Sprintf("%.2f", nodeTypeBonus))
	}
	totalScore += nodeTypeBonus

	// Log detailed scoring breakdown
	klog.V(5).InfoS("Performance score breakdown",
		"freeCPU", fmt.Sprintf("%.2f", freeCPU),
		"effectiveCapacity", fmt.Sprintf("%.2f", effectiveCapacity),
		"headroomScore", fmt.Sprintf("%.2f", headroomScore),
		"cpuUtilization", fmt.Sprintf("%.2f%%", metrics.CPUUtilization),
		"lowUtilScore", fmt.Sprintf("%.2f", lowUtilScore),
		"podCount", fmt.Sprintf("%.0f", metrics.PodCount),
		"podCountScore", fmt.Sprintf("%.2f", podCountScore),
		"weightedHeadroom", fmt.Sprintf("%.2f (%.0f%%)", PerformanceHeadroomWeight*headroomScore, PerformanceHeadroomWeight*100),
		"weightedUtil", fmt.Sprintf("%.2f (%.0f%%)", PerformanceLowUtilWeight*lowUtilScore, PerformanceLowUtilWeight*100),
		"weightedPodCount", fmt.Sprintf("%.2f (%.0f%%)", PerformanceLowPodCountWeight*podCountScore, PerformanceLowPodCountWeight*100),
		"totalScore", fmt.Sprintf("%.2f", totalScore))

	return totalScore
}

// calculateCostEfficiencyScore calculates score for cost-efficiency mode
func calculateCostEfficiencyScore(metrics NodeMetrics, effectiveCapacity float64) float64 {
	// Calculate packing score (prefer nodes with higher utilization)
	packingScore := math.Min(100.0, (metrics.RequestedCPU/effectiveCapacity)*100.0)

	// Calculate hot node penalty (avoid nodes that are too hot)
	hotPenalty := 0.0
	if metrics.CPUUtilization > HotNodeThreshold {
		hotPenalty = math.Min(100.0,
			((metrics.CPUUtilization-HotNodeThreshold)/(100.0-HotNodeThreshold))*100.0)
	}

	// Calculate weighted total
	totalScore := math.Max(0, (CostEfficiencyPackingWeight*packingScore)-(CostEfficiencyHotPenaltyWeight*hotPenalty))

	// Log detailed scoring breakdown
	klog.V(5).InfoS("Cost-efficiency score breakdown",
		"requestedCPU", fmt.Sprintf("%.2f", metrics.RequestedCPU),
		"effectiveCapacity", fmt.Sprintf("%.2f", effectiveCapacity),
		"utilizationRatio", fmt.Sprintf("%.2f%%", (metrics.RequestedCPU/effectiveCapacity)*100),
		"packingScore", fmt.Sprintf("%.2f", packingScore),
		"cpuUtilization", fmt.Sprintf("%.2f%%", metrics.CPUUtilization),
		"hotNodeThreshold", fmt.Sprintf("%.2f%%", HotNodeThreshold),
		"hotPenalty", fmt.Sprintf("%.2f", hotPenalty),
		"weightedPacking", fmt.Sprintf("%.2f (%.0f%%)", CostEfficiencyPackingWeight*packingScore, CostEfficiencyPackingWeight*100),
		"weightedPenalty", fmt.Sprintf("%.2f (%.0f%%)", CostEfficiencyHotPenaltyWeight*hotPenalty, CostEfficiencyHotPenaltyWeight*100),
		"totalScore", fmt.Sprintf("%.2f", totalScore))

	return totalScore
}

// applyRiskPenalties applies penalties based on combined risk
func applyRiskPenalties(score float64, config OvercommitConfig) float64 {
	originalScore := score
	totalPenalty := 0.0

	// Extreme risk penalty (combinedRisk > 8.0)
	if config.CombinedRisk > ExtremeRiskThreshold {
		penalty := (config.CombinedRisk - ExtremeRiskThreshold) * 20.0
		score -= penalty
		totalPenalty += penalty
		klog.V(5).InfoS("Applied extreme risk penalty",
			"combinedRisk", fmt.Sprintf("%.2f", config.CombinedRisk),
			"threshold", fmt.Sprintf("%.2f", ExtremeRiskThreshold),
			"penalty", fmt.Sprintf("%.2f", penalty),
			"scoreAfter", fmt.Sprintf("%.2f", score))
	}

	// High risk penalty for KVM nodes in performance mode (combinedRisk > 5.0)
	if config.CombinedRisk > HighRiskThreshold &&
		config.NodeType == NodeTypeKVM &&
		config.SchedulingMode == ModePerformance {
		penalty := (config.CombinedRisk - HighRiskThreshold) * 10.0
		score -= penalty
		totalPenalty += penalty
		klog.V(5).InfoS("Applied KVM high-risk penalty",
			"combinedRisk", fmt.Sprintf("%.2f", config.CombinedRisk),
			"threshold", fmt.Sprintf("%.2f", HighRiskThreshold),
			"nodeType", config.NodeType,
			"schedulingMode", config.SchedulingMode,
			"penalty", fmt.Sprintf("%.2f", penalty),
			"scoreAfter", fmt.Sprintf("%.2f", score))
	}

	// Moderate risk penalty for performance mode (combinedRisk > 3.0)
	if config.CombinedRisk > 3.0 && config.SchedulingMode == ModePerformance {
		penalty := (config.CombinedRisk - 3.0) * 5.0
		score -= penalty
		totalPenalty += penalty
		klog.V(5).InfoS("Applied moderate risk penalty",
			"combinedRisk", fmt.Sprintf("%.2f", config.CombinedRisk),
			"threshold", "3.00",
			"schedulingMode", config.SchedulingMode,
			"penalty", fmt.Sprintf("%.2f", penalty),
			"scoreAfter", fmt.Sprintf("%.2f", score))
	}

	// Log total risk penalties if any were applied
	if originalScore != score {
		klog.V(4).InfoS("Total risk penalties applied",
			"originalScore", fmt.Sprintf("%.2f", originalScore),
			"finalScore", fmt.Sprintf("%.2f", score),
			"totalPenalty", fmt.Sprintf("%.2f", totalPenalty),
			"combinedRisk", fmt.Sprintf("%.2f", config.CombinedRisk),
			"nodeType", config.NodeType,
			"schedulingMode", config.SchedulingMode)
	}

	return score
}

func applyL0ThrottlingPenalty(score float64, metrics NodeMetrics, config OvercommitConfig) float64 {
	klog.V(2).InfoS("L0/hyptop input for scoring",
		"nodeL0Host", config.L0HypervisorHost,
		"l0CPU", fmt.Sprintf("%.2f%%", metrics.L0HypervisorCPU),
		"threshold", fmt.Sprintf("%.2f%%", L0HypervisorCPUThreshold),
	)

	if config.L0HypervisorHost == "" {
		return score
	}
	if metrics.L0HypervisorCPU <= 0 {
		klog.V(2).InfoS("L0/hyptop metric missing or zero (no penalty possible)",
			"nodeL0Host", config.L0HypervisorHost,
			"l0CPU", fmt.Sprintf("%.2f%%", metrics.L0HypervisorCPU),
		)
		return score
	}

	if metrics.L0HypervisorCPU > L0HypervisorCPUThreshold {
		excessCPU := metrics.L0HypervisorCPU - L0HypervisorCPUThreshold
		// Aggressive penalty: 2x the excess percentage
		penalty := excessCPU * 2.0
		originalScore := score
		score -= penalty

		// Log L0 throttling penalty
		klog.V(4).InfoS("Applied L0 hypervisor throttling penalty",
			"l0Host", config.L0HypervisorHost,
			"l0CPU", fmt.Sprintf("%.2f%%", metrics.L0HypervisorCPU),
			"threshold", fmt.Sprintf("%.2f%%", L0HypervisorCPUThreshold),
			"excessCPU", fmt.Sprintf("%.2f%%", excessCPU),
			"penalty", fmt.Sprintf("%.2f", penalty),
			"originalScore", fmt.Sprintf("%.2f", originalScore),
			"finalScore", fmt.Sprintf("%.2f", score))
	} else {
		// Log that L0 is healthy (only at v=6 to avoid spam)
		klog.V(6).InfoS("L0 hypervisor healthy, no penalty applied",
			"l0Host", config.L0HypervisorHost,
			"l0CPU", fmt.Sprintf("%.2f%%", metrics.L0HypervisorCPU),
			"threshold", fmt.Sprintf("%.2f%%", L0HypervisorCPUThreshold))
	}

	return score
}

// normalizeScore clamps score to 0-100 range
func normalizeScore(score float64) int64 {
	normalized := int64(math.Round(score))

	// Clamp to 0-100 range
	if normalized < 0 {
		klog.V(5).InfoS("Clamping negative score to 0",
			"originalScore", fmt.Sprintf("%.2f", score),
			"normalizedScore", 0)
		return 0
	}

	if normalized > 100 {
		klog.V(5).InfoS("Clamping score above 100",
			"originalScore", fmt.Sprintf("%.2f", score),
			"normalizedScore", 100)
		return 100
	}

	return normalized
}
