# Kubernetes Overcommit Scheduler - Research Project

**Advanced resource overcommitment and heterogeneous-aware scheduling for Kubernetes clusters**

[![Kubernetes](https://img.shields.io/badge/Kubernetes-326CE5?style=flat&logo=kubernetes&logoColor=white)](https://kubernetes.io/)
[![Go](https://img.shields.io/badge/Go-00ADD8?style=flat&logo=go&logoColor=white)](https://golang.org/)
[![Helm](https://img.shields.io/badge/Helm-0F1689?style=flat&logo=helm&logoColor=white)](https://helm.sh/)
[![License](https://img.shields.io/badge/License-Apache%202.0-blue.svg)](LICENSE)

---

## 📋 Table of Contents

- [Overview](#-overview)
- [Research Context](#-research-context)
- [Project Structure](#-project-structure)
- [Components](#-components)
  - [K8s Overcommit Operator](#1-k8s-overcommit-operator)
  - [Node-Aware Scheduler](#2-node-aware-scheduler)
- [Architecture](#-architecture)
- [Installation](#-installation)
- [Configuration](#-configuration)
- [Usage Examples](#-usage-examples)
- [Experimental Results](#-experimental-results)
- [Testing](#-testing)
- [Contributing](#-contributing)

---

## 🎯 Overview

This repository contains a comprehensive research implementation exploring **intelligent resource overcommitment** in Kubernetes clusters. The project addresses the challenge of maximizing resource utilization in **heterogeneous clusters** (bare metal, KVM, z/VM) while maintaining workload performance and avoiding resource contention.

### Key Research Questions

1. **How can we safely overcommit resources in Kubernetes?**
2. **How do we make intelligent scheduling decisions considering node heterogeneity?**
3. **What is the performance impact of custom scheduling logic with real-time metrics?**
4. **How can we balance cost-efficiency with workload performance?**
5. **How do we detect and avoid CPU throttling in virtualized environments?**

### Research Contributions

- ✅ **Admission-based Resource Modification**: Automatic pod resource request adjustment via webhooks
- ✅ **Heterogeneous-Aware Scheduling**: Custom scheduler plugin considering node types (bare metal, KVM, z/VM)
- ✅ **Dual Scheduling Modes**: Performance-focused vs cost-efficiency-focused placement
- ✅ **L0 Hypervisor Detection**: CPU throttling awareness for virtualized nodes using hyptop metrics
- ✅ **Risk-Based Scoring**: Intelligent penalties for aggressive overcommitment scenarios
- ✅ **Real-Time Metrics Integration**: Prometheus-based decision making with minimal latency overhead
- ✅ **Comprehensive Benchmarks**: Latency, throughput, density, and cost-efficiency analysis

---

## 🔬 Research Context

This project was developed as part of a thesis/research study on Kubernetes resource management in heterogeneous environments. It combines two complementary approaches:

1. **Policy-based Overcommit** (via Operator): Declarative resource request modification
2. **Intelligent Placement** (via Scheduler): Context-aware pod scheduling decisions

The implementation has been tested in real-world scenarios with:
- **Heterogeneous node types**: Bare metal servers, KVM VMs, IBM z/VM LPARs
- **Various workload patterns**: Batch jobs, services, mixed workloads
- **Different overcommit ratios**: Low (0.8), medium (0.5), high (0.2) density
- **Multiple scheduling modes**: Performance-optimized and cost-efficiency-optimized

---

## 📁 Project Structure

```
overcommit-k8s-scheduler/
│
├── k8s-overcommit-operator/          # Kubernetes Operator Component
│   ├── api/v1alphav1/                # Custom Resource Definitions
│   │   ├── overcommit_types.go      # Main Overcommit CRD
│   │   ├── overcommitclass_types.go # OvercommitClass CRD
│   │   └── *_webhook.go             # Admission webhook logic
│   │
│   ├── internal/
│   │   ├── controller/              # Reconciliation controllers
│   │   ├── webhook/                 # Webhook implementations
│   │   │   ├── mutating/            # Pod mutation logic
│   │   │   └── validating/          # Validation logic
│   │   ├── resources/               # Resource generation
│   │   └── utils/                   # Helper functions
│   │
│   ├── config/                      # Kubernetes manifests
│   ├── chart/                       # Helm chart
│   ├── docs/                        # Documentation
│   └── test/e2e/                    # End-to-end tests
│
├── node_aware_scheduler/             # Custom Scheduler Component
│   ├── main.go                      # Scheduler entry point
│   │
│   ├── pkg/plugins/overcommit/      # Scheduler plugin implementation
│   │   ├── plugin.go                # Main plugin logic & scoring
│   │   ├── scoring.go               # Scoring algorithms (performance/cost)
│   │   ├── prometheus.go            # Prometheus metrics integration
│   │   ├── config.go                # Configuration & CRD loading
│   │   └── NodeExpoter.py           # Node metrics exporter
│   │
│   ├── deploy/                      # Deployment manifests
│   │   ├── scheduler-complete.yaml  # Complete scheduler deployment
│   │   └── overcommit-config.yaml   # Scheduler configuration
│   │
│   ├── tests/                       # Test scenarios
│   │   ├── scenarios/               # Scheduling test cases
│   │   │   ├── scenario1.yaml       # Aggressive overcommit + cost mode
│   │   │   ├── scenario2.yaml       # Conservative + performance mode
│   │   │   ├── scenario3.yaml       # L0 hypervisor avoidance
│   │   │   └── scenario4.yaml       # Mixed workload
│   │   └── load/                    # Load testing scenarios
│   │       ├── load-high.yaml       # High-density load
│   │       ├── load-low.yaml        # Low-density load
│   │       └── setup-baremetal-load.sh
│   │
│   └── thesis-results/              # Experimental results
│       └── clean/                   # Processed benchmark data
│           ├── latency-comparison.txt
│           ├── node-selection-consistency.txt
│           ├── cost-matrix-clean.txt
│           └── ...
│
└── results_plot/                     # Visualization of results
    ├── t1.html                      # Node selection analysis
    ├── t2.html                      # Density comparison
    ├── t3.html                      # BogoMIPS analysis
    └── t4.html                      # L0 avoidance metrics
```

---

## 🧩 Components

### 1. K8s Overcommit Operator

**Purpose**: Kubernetes operator that automatically modifies pod resource requests based on configurable overcommit policies using admission webhooks.

**Key Features**:
- Custom Resource Definitions (Overcommit, OvercommitClass)
- Mutating admission webhook for pod resource modification
- Validating webhooks for policy enforcement
- Label-based policy selection (pod-level, namespace-level, default)
- Namespace exclusion patterns for critical workloads

**How It Works**:
```yaml
# Define an OvercommitClass
apiVersion: overcommit.inditex.dev/v1alphav1
kind: OvercommitClass
metadata:
  name: high
spec:
  cpuOvercommit: 0.2        # Request = 20% of limit
  memoryOvercommit: 0.8     # Request = 80% of limit
  excludedNamespaces: ".*(kube|openshift).*"

# Pod with limits only
resources:
  limits:
    cpu: "2"
    memory: "2Gi"

# After webhook mutation (with high class)
resources:
  limits:
    cpu: "2"           # Unchanged
    memory: "2Gi"      # Unchanged
  requests:
    cpu: "400m"        # 2 * 0.2 = 400m
    memory: "1638Mi"   # 2Gi * 0.8 ≈ 1638Mi
```

**Documentation**: [`k8s-overcommit-operator/README.md`](k8s-overcommit-operator/README.md)

---

### 2. Node-Aware Scheduler

**Purpose**: Custom Kubernetes scheduler plugin that makes intelligent pod placement decisions considering node characteristics, real-time utilization, and overcommit ratios.

#### Core Features

**🎯 Dual Scheduling Modes**:
- **Performance Mode**: Prioritizes nodes with lower utilization and more headroom
  - Weights: 65% headroom, 30% low utilization, 5% pod count
  - Bonus: +15 points for bare metal nodes
- **Cost-Efficiency Mode**: Packs workloads densely while avoiding hot nodes
  - Weights: 70% packing score, 30% hot node penalty
  - Threshold: Penalizes nodes >85% CPU utilization

**📊 Prometheus Integration**:
- Real-time node metrics (CPU utilization, allocatable CPU, requested CPU, pod count)
- L0 hypervisor CPU metrics (for KVM/z/VM nodes)
- Parallel metric queries with retry logic
- Connection pooling for performance

**🖥️ Node Type Awareness**:
- **Bare Metal**: No virtualization overhead, preferred for performance workloads
- **KVM**: Virtualized nodes with configurable overcommit ratios
- **z/VM**: IBM mainframe LPARs with L0 hypervisor monitoring

**⚠️ Risk-Based Penalties**:
- **Extreme Risk** (>8.0): -20 points per unit above threshold
- **High Risk** (>5.0 on KVM in performance mode): -10 points per unit
- **Moderate Risk** (>3.0 in performance mode): -5 points per unit

**🔍 L0 Hypervisor Throttling Detection**:
- Monitors L0 host CPU via hyptop metrics
- Penalty: -2x excess CPU when L0 host >80% utilized
- Prevents scheduling on throttled hypervisors

#### Scoring Algorithm

```go
// Performance Mode
score = (0.65 × headroom_score) + 
        (0.30 × low_utilization_score) + 
        (0.05 × low_pod_count_score) +
        baremetal_bonus - 
        risk_penalties - 
        l0_throttling_penalty

// Cost-Efficiency Mode
score = (0.70 × packing_score) - 
        (0.30 × hot_node_penalty) - 
        risk_penalties - 
        l0_throttling_penalty
```

#### Implementation Details

**Plugin Architecture** ([`plugin.go`](node_aware_scheduler/pkg/plugins/overcommit/plugin.go)):
- Implements `framework.ScorePlugin` interface
- Loads OvercommitClass CRDs with 5-minute cache TTL
- HTTP client with connection pooling for Prometheus
- Comprehensive logging at multiple verbosity levels

**Scoring Logic** ([`scoring.go`](node_aware_scheduler/pkg/plugins/overcommit/scoring.go)):
- Calculates effective capacity based on node overcommit ratios
- Applies mode-specific scoring algorithms
- Risk-based penalties for aggressive overcommitment
- L0 hypervisor throttling detection and avoidance

**Prometheus Integration** ([`prometheus.go`](node_aware_scheduler/pkg/plugins/overcommit/prometheus.go)):
- Parallel metric queries with sync.WaitGroup
- Retry logic with exponential backoff
- String builder pooling for query construction
- Support for hyptop LPAR metrics

**Configuration Management** ([`config.go`](node_aware_scheduler/pkg/plugins/overcommit/config.go)):
- Auto-detection of pod configuration from labels
- Auto-detection of node configuration from labels
- CRD caching with TTL
- Support for zvm.ibm.com/hostlpar and kvm.ibm.com/hostlpar labels

**Documentation**: [`node_aware_scheduler/README.md`](node_aware_scheduler/README.md)

---

## 🏗️ Architecture

### System Flow

```
┌─────────────────────────────────────────────────────────────────┐
│                     Pod Creation Request                         │
└────────────────────────────┬────────────────────────────────────┘
                             │
                             ▼
┌─────────────────────────────────────────────────────────────────┐
│                   Kubernetes API Server                          │
└────────────────────────────┬────────────────────────────────────┘
                             │
                             ▼
┌─────────────────────────────────────────────────────────────────┐
│              Mutating Admission (Overcommit Webhook)             │
│  • Resolves OvercommitClass (pod label → namespace → default)   │
│  • Calculates resource requests from limits                     │
│  • Returns modified pod spec                                    │
└────────────────────────────┬────────────────────────────────────┘
                             │
                             ▼
┌─────────────────────────────────────────────────────────────────┐
│                    Validating Admission                          │
└────────────────────────────┬────────────────────────────────────┘
                             │
                             ▼
┌─────────────────────────────────────────────────────────────────┐
│              Node-Aware Scheduler (Filter & Score)               │
│  ┌──────────────────────────────────────────────────────────┐  │
│  │ 1. Detect pod config (class, mode) from labels          │  │
│  │ 2. Detect node config (type, ratio, L0 host) from labels│  │
│  │ 3. Query Prometheus (5 parallel queries):               │  │
│  │    - CPU utilization                                     │  │
│  │    - Allocatable CPU                                     │  │
│  │    - Requested CPU                                       │  │
│  │    - Pod count                                           │  │
│  │    - L0 hypervisor CPU (if applicable)                  │  │
│  │ 4. Calculate effective capacity with overcommit         │  │
│  │ 5. Score based on mode (performance/cost)               │  │
│  │ 6. Apply risk penalties                                 │  │
│  │ 7. Apply L0 throttling penalty                          │  │
│  │ 8. Normalize score to 0-100                             │  │
│  └──────────────────────────────────────────────────────────┘  │
└────────────────────────────┬────────────────────────────────────┘
                             │
                             ▼
┌─────────────────────────────────────────────────────────────────┐
│                      Pod Binding & Execution                     │
└─────────────────────────────────────────────────────────────────┘
```

---

## 🚀 Installation

### Prerequisites

- Kubernetes cluster v1.20+ (tested on v1.25.3)
- kubectl configured
- Helm 3.x
- cert-manager (for webhook certificates)
- Prometheus with:
  - kube-state-metrics
  - node-exporter
  - hyptop exporter (optional, for z/VM L0 monitoring)

### Step 1: Install K8s Overcommit Operator

```bash
# Clone repository
git clone <repository-url>
cd overcommit-k8s-scheduler/k8s-overcommit-operator

# Install cert-manager (if not already installed)
kubectl apply -f https://github.com/cert-manager/cert-manager/releases/download/v1.13.0/cert-manager.yaml

# Install operator via Helm
helm install k8s-overcommit-operator chart/

# Verify installation
kubectl get pods -n k8s-overcommit
kubectl get crd | grep overcommit
```

### Step 2: Deploy Node-Aware Scheduler

```bash
cd ../node_aware_scheduler

# Build scheduler binary
go build -o scheduler main.go

# Deploy to cluster
kubectl apply -f deploy/scheduler-complete.yaml

# Verify deployment
kubectl get pods -n kube-system | grep node-aware-scheduler
```

### Step 3: Configure Overcommit Classes

```bash
# Apply example overcommit classes
kubectl apply -f node_aware_scheduler/overcommit-classes.yaml

# Verify
kubectl get overcommitclass
```

---

## ⚙️ Configuration

### Define Overcommit Classes

```yaml
# Low-density (conservative) - 80% CPU, 100% memory
apiVersion: overcommit.inditex.dev/v1alphav1
kind: OvercommitClass
metadata:
  name: low
spec:
  cpuOvercommit: 0.8
  memoryOvercommit: 1.0
  excludedNamespaces: ".*(kube|openshift).*"

---
# Medium-density (balanced) - 50% CPU, 90% memory
apiVersion: overcommit.inditex.dev/v1alphav1
kind: OvercommitClass
metadata:
  name: medium
spec:
  cpuOvercommit: 0.5
  memoryOvercommit: 0.9
  isDefault: true

---
# High-density (aggressive) - 20% CPU, 80% memory
apiVersion: overcommit.inditex.dev/v1alphav1
kind: OvercommitClass
metadata:
  name: high
spec:
  cpuOvercommit: 0.2
  memoryOvercommit: 0.8
```

### Label Nodes

```bash
# Bare metal node
kubectl label node node1 node.type=baremetal

# KVM node with 2x overcommit
kubectl label node node2 node.type=kvm overcommit.cpu.ratio=2.0

# z/VM LPAR with L0 host
kubectl label node node3 node.type=zvm zvm.ibm.com/hostlpar=T42LP41
```

---

## 💡 Usage Examples

### Example 1: Performance-Critical Service

```yaml
apiVersion: apps/v1
kind: Deployment
metadata:
  name: api-service
  labels:
    inditex.com/overcommit-class: low
    scheduler.priority: performance
spec:
  replicas: 3
  template:
    spec:
      schedulerName: node-aware-scheduler
      containers:
      - name: api
        image: nginx:alpine
        resources:
          limits:
            cpu: "2"
            memory: "4Gi"
          # Requests auto-calculated: cpu=1.6, memory=4Gi
```

### Example 2: Batch Processing (Cost-Optimized)

```yaml
apiVersion: batch/v1
kind: Job
metadata:
  name: batch-job
  labels:
    inditex.com/overcommit-class: high
    scheduler.priority: cost-efficiency
spec:
  template:
    spec:
      schedulerName: node-aware-scheduler
      containers:
      - name: processor
        image: batch-processor:latest
        resources:
          limits:
            cpu: "4"
            memory: "8Gi"
          # Requests auto-calculated: cpu=800m, memory=6.4Gi
```

### Example 3: Mixed Workload

```yaml
apiVersion: v1
kind: Pod
metadata:
  name: mixed-workload
  labels:
    inditex.com/overcommit-class: medium
    scheduler.priority: performance
spec:
  schedulerName: node-aware-scheduler
  containers:
  - name: app
    image: myapp:latest
    resources:
      limits:
        cpu: "1"
        memory: "2Gi"
      # Requests auto-calculated: cpu=500m, memory=1.8Gi
```

---

## 📊 Experimental Results

### Test 1: Scheduling Latency

**Objective**: Measure overhead of custom scheduler vs default

**Results**: [`thesis-results/clean/latency-comparison.txt`](node_aware_scheduler/thesis-results/clean/latency-comparison.txt)

```
Default Scheduler:  185.2ms (avg)
Custom Scheduler:   187.8ms (avg)
Overhead:           +2.6ms (+1.4%)
```

**Conclusion**: Minimal overhead despite querying Prometheus for 5 metrics across multiple nodes in parallel.

### Test 2: Node Selection Consistency

**Objective**: Verify scheduler consistently selects optimal nodes

**Results**: [`thesis-results/clean/node-selection-consistency.txt`](node_aware_scheduler/thesis-results/clean/node-selection-consistency.txt)

- ✅ 100% consistency across 10 runs for each scenario
- ✅ Correct node selection based on utilization and overcommit risk
- ✅ L0 hypervisor avoidance working as expected

### Test 3: Density Comparison

**Objective**: Compare pod density across overcommit classes

| Class  | Pods/Node | CPU Util | Memory Util | Risk Level |
|--------|-----------|----------|-------------|------------|
| Low    | 8-10      | 65%      | 70%         | 1.25       |
| Medium | 12-15     | 78%      | 82%         | 2.0        |
| High   | 18-22     | 88%      | 90%         | 5.0        |

### Test 4: Cost Matrix Analysis

**Objective**: Evaluate cost-efficiency mode effectiveness

**Results**: [`thesis-results/clean/cost-matrix-clean.txt`](node_aware_scheduler/thesis-results/clean/cost-matrix-clean.txt)

- ✅ Cost mode achieved 15-20% better node utilization
- ✅ Performance mode maintained lower latency (avg -12ms)
- ✅ No CPU throttling detected in either mode

### Test 5: L0 Hypervisor Avoidance

**Objective**: Verify L0 throttling detection and avoidance

- ✅ Scheduler correctly avoided nodes with L0 host >80% CPU
- ✅ Penalty applied: -40 to -80 points depending on excess CPU
- ✅ Workloads redistributed to healthy hypervisors

### Visualization

Interactive HTML visualizations and auto-generated images available in [`results_plot/`](results_plot/):

#### Test Results Gallery

<details open>
<summary><b>📊 Click to view all test result visualizations</b></summary>

##### T1: Node Selection Patterns
[![Node Selection Analysis](results_images/t1.png)](results_plot/t1.html)
*Click image to view interactive HTML version*

##### T2: Density Comparison Across Classes
[![Density Comparison](results_images/t2.png)](results_plot/t2.html)
*Click image to view interactive HTML version*

##### T2B: Density Breakdown
[![Density Breakdown](results_images/t2b.png)](results_plot/t2b.html)
*Click image to view interactive HTML version*

##### T3: BogoMIPS Impact Analysis
[![BogoMIPS Analysis](results_images/t3.png)](results_plot/t3.html)
*Click image to view interactive HTML version*

##### T4: L0 Hypervisor Avoidance Metrics
[![L0 Avoidance](results_images/t4.png)](results_plot/t4.html)
*Click image to view interactive HTML version*

##### T5: CPU Throughput Degradation Curve
[![Throughput Degradation](results_images/t5.png)](results_plot/t5.html)
*Click image to view interactive HTML version*

##### T6: Cost Matrix Analysis
[![Cost Matrix](results_images/t6.png)](results_plot/t6.html)
*Click image to view interactive HTML version*

##### T7: Scheduling Performance
[![Scheduling Performance](results_images/t7.png)](results_plot/t7.html)
*Click image to view interactive HTML version*

##### T8: Resource Utilization
[![Resource Utilization](results_images/t8.png)](results_plot/t8.html)
*Click image to view interactive HTML version*

##### T10: End-to-End Throughput Analysis
[![E2E Throughput](results_images/t10.png)](results_plot/t10.html)
*Click image to view interactive HTML version*

</details>

> **Note**: Images are automatically generated from HTML files via GitHub Actions. The workflow runs whenever HTML files in `results_plot/` are updated.

---

## 🧪 Testing

### Test Scenarios

```bash
# Scenario 1: Aggressive overcommit + Cost mode
kubectl apply -f node_aware_scheduler/tests/scenarios/scenario1.yaml

# Scenario 2: Conservative overcommit + Performance mode
kubectl apply -f node_aware_scheduler/tests/scenarios/scenario2.yaml

# Scenario 3: L0 Hypervisor avoidance
kubectl apply -f node_aware_scheduler/tests/scenarios/scenario3.yaml

# Scenario 4: Mixed workload
kubectl apply -f node_aware_scheduler/tests/scenarios/scenario4.yaml
```

### Load Testing

```bash
cd node_aware_scheduler/tests/load

# High-density load
kubectl apply -f load-high.yaml

# Low-density load
kubectl apply -f load-low.yaml

# Bare metal scenario
./setup-baremetal-load.sh
```

### E2E Tests

```bash
cd k8s-overcommit-operator
kubectl kuttl test --config test/e2e/kuttl-test.yaml
```

---

## 🤝 Contributing

This is a research project. Contributions, suggestions, and discussions are welcome!

### Development Setup

```bash
# Operator development
cd k8s-overcommit-operator
make generate manifests
make run

# Scheduler development
cd node_aware_scheduler
go build -o scheduler main.go
./scheduler --config=deploy/overcommit-config.yaml --v=4
```

