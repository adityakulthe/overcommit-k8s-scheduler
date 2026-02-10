package overcommit

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/klog/v2"
)

const (
	// Scheduling modes
	ModePerformance    = "performance"
	ModeCostEfficiency = "cost-efficiency"
	DefaultMode        = ModePerformance

	// Label keys
	PriorityLabelKey         = "scheduler.priority"
	OvercommitClassLabelKey  = "inditex.com/overcommit-class"
	NodeTypeLabelKey         = "node.type"
	OvercommitRatioLabelKey  = "overcommit.cpu.ratio"
	L0HypervisorHostLabelKey = "l0-hypervisor-host"

	// Node types
	NodeTypeBaremetal = "baremetal"
	NodeTypeKVM       = "kvm"
	NodeTypeZVM       = "zvm" // IBM z/VM hypervisor

	// Defaults
	DefaultNodeType        = NodeTypeBaremetal
	DefaultOvercommitRatio = 1.0
	DefaultOvercommitClass = "medium"

	// Cache settings
	CacheTTL = 5 * time.Minute
)

var (
	overcommitClassGVR = schema.GroupVersionResource{
		Group:    "overcommit.inditex.dev",
		Version:  "v1alphav1",
		Resource: "overcommitclasses",
	}
)

// OvercommitClassSpec represents the spec from the CRD
type OvercommitClassSpec struct {
	CPURatio    float64
	MemoryRatio float64
}

// OvercommitConfig holds configuration for overcommit scheduling
type OvercommitConfig struct {
	OvercommitClass     string
	SchedulingMode      string
	NodeType            string
	PodCPURatio         float64
	PodMemoryRatio      float64
	NodeOvercommitRatio float64
	CombinedRisk        float64
	L0HypervisorHost    string
}

// classCache manages CRD class definitions with TTL
type classCache struct {
	mu        sync.RWMutex
	classes   map[string]OvercommitClassSpec
	expiresAt time.Time
}

func (c *classCache) get(name string) (OvercommitClassSpec, bool) {
	c.mu.RLock()
	spec, found := c.classes[name]
	c.mu.RUnlock()
	return spec, found
}

func (c *classCache) set(classes map[string]OvercommitClassSpec, ttl time.Duration) {
	c.mu.Lock()
	c.classes = classes
	c.expiresAt = time.Now().Add(ttl)
	c.mu.Unlock()
}

func (c *classCache) isExpired() bool {
	c.mu.RLock()
	expired := time.Now().After(c.expiresAt)
	c.mu.RUnlock()
	return expired
}

func (c *classCache) isEmpty() bool {
	c.mu.RLock()
	empty := len(c.classes) == 0
	c.mu.RUnlock()
	return empty
}

// loadOvercommitClassesFromCRD loads all OvercommitClass CRDs
func (pl *Overcommit) loadOvercommitClassesFromCRD(ctx context.Context) error {
	if !pl.cache.isExpired() && !pl.cache.isEmpty() {
		return nil
	}

	list, err := pl.dynamicClient.Resource(overcommitClassGVR).List(ctx, metav1.ListOptions{})
	if err != nil {
		return fmt.Errorf("failed to list OvercommitClass CRDs: %w", err)
	}

	classes := make(map[string]OvercommitClassSpec, len(list.Items))
	for i := range list.Items {
		name := list.Items[i].GetName()
		spec, found, err := unstructured.NestedMap(list.Items[i].Object, "spec")
		if err != nil || !found {
			continue
		}

		cpuOvercommit, found, err := unstructured.NestedFloat64(spec, "cpuOvercommit")
		if err != nil || !found {
			continue
		}

		memoryOvercommit, found, err := unstructured.NestedFloat64(spec, "memoryOvercommit")
		if err != nil || !found {
			continue
		}

		classes[name] = OvercommitClassSpec{
			CPURatio:    cpuOvercommit,
			MemoryRatio: memoryOvercommit,
		}
	}

	pl.cache.set(classes, CacheTTL)
	return nil
}

// getOvercommitClassSpec retrieves spec for a given class name
func (pl *Overcommit) getOvercommitClassSpec(ctx context.Context, className string) (OvercommitClassSpec, error) {
	if err := pl.loadOvercommitClassesFromCRD(ctx); err != nil {
		return OvercommitClassSpec{}, err
	}

	spec, found := pl.cache.get(className)
	if !found {
		return OvercommitClassSpec{}, fmt.Errorf("OvercommitClass '%s' not found", className)
	}

	return spec, nil
}

// getDefaultClassSpec returns the default class spec with fallback
func (pl *Overcommit) getDefaultClassSpec(ctx context.Context) OvercommitClassSpec {
	spec, err := pl.getOvercommitClassSpec(ctx, DefaultOvercommitClass)
	if err != nil {
		return OvercommitClassSpec{CPURatio: 0.5, MemoryRatio: 0.8}
	}

	return spec
}

// detectPodConfiguration auto-detects pod-level overcommit configuration from labels
func (pl *Overcommit) detectPodConfiguration(ctx context.Context, pod *v1.Pod) OvercommitConfig {
	config := OvercommitConfig{
		OvercommitClass: DefaultOvercommitClass,
		SchedulingMode:  DefaultMode,
	}

	spec := pl.getDefaultClassSpec(ctx)
	config.PodCPURatio = spec.CPURatio
	config.PodMemoryRatio = spec.MemoryRatio

	if pod.Labels == nil {
		return config
	}

	if class, exists := pod.Labels[OvercommitClassLabelKey]; exists {
		if s, err := pl.getOvercommitClassSpec(ctx, class); err == nil {
			config.OvercommitClass = class
			config.PodCPURatio = s.CPURatio
			config.PodMemoryRatio = s.MemoryRatio
		}
	}

	if mode, exists := pod.Labels[PriorityLabelKey]; exists {
		if mode == ModePerformance || mode == ModeCostEfficiency {
			config.SchedulingMode = mode
		}
	}

	return config
}

// detectNodeConfiguration auto-detects node-level configuration from labels
func detectNodeConfiguration(node *v1.Node) OvercommitConfig {
	config := OvercommitConfig{
		NodeType:            DefaultNodeType,
		NodeOvercommitRatio: DefaultOvercommitRatio,
	}

	if node.Labels == nil {
		return config
	}

	// Support baremetal, KVM, and zVM node types
	if nodeType, exists := node.Labels[NodeTypeLabelKey]; exists {
		if nodeType == NodeTypeBaremetal || nodeType == NodeTypeKVM || nodeType == NodeTypeZVM {
			config.NodeType = nodeType
		}
	}

	if ratioStr, exists := node.Labels[OvercommitRatioLabelKey]; exists {
		if ratio, err := strconv.ParseFloat(ratioStr, 64); err == nil {
			config.NodeOvercommitRatio = ratio
		}
	}

	// Extract L0 hypervisor host for zVM nodes
	if config.NodeType == NodeTypeZVM {
		if hostLpar, exists := node.Labels["zvm.ibm.com/hostlpar"]; exists {
			config.L0HypervisorHost = strings.ToUpper(hostLpar)
			klog.V(5).InfoS("Detected zVM hypervisor host",
				"node", node.Name,
				"l0Host", config.L0HypervisorHost)
		}
	}

	// Extract L0 hypervisor host for KVM nodes
	if config.NodeType == NodeTypeKVM {
		if hostLpar, exists := node.Labels["kvm.ibm.com/hostlpar"]; exists {
			config.L0HypervisorHost = strings.ToUpper(hostLpar)
			klog.V(5).InfoS("Detected KVM hypervisor host",
				"node", node.Name,
				"l0Host", config.L0HypervisorHost)
		}
	}

	// Fallback: check manual label (for backward compatibility)
	if config.L0HypervisorHost == "" {
		if l0Host, exists := node.Labels[L0HypervisorHostLabelKey]; exists {
			config.L0HypervisorHost = strings.ToUpper(l0Host)
			klog.V(5).InfoS("Detected L0 host from manual label",
				"node", node.Name,
				"l0Host", config.L0HypervisorHost)
		}
	}

	return config
}

// isVirtualizedNode checks if node is running under a hypervisor
func isVirtualizedNode(nodeType string) bool {
	return nodeType == NodeTypeKVM || nodeType == NodeTypeZVM
}
