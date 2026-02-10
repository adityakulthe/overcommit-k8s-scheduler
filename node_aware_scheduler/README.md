# Node-Aware Scheduler

Kubernetes scheduler plugin with intelligent resource overcommitment for heterogeneous clusters.

## Description

This scheduler extends the Kubernetes scheduling framework with overcommit-aware pod placement. It supports multiple node types , integrates with Prometheus for real-time metrics, and provides two scheduling modes: performance-focused and cost-efficiency-focused scheduling.

## Features

- Resource overcommit ratios configurable via Custom Resource Definitions
- Performance mode: prioritizes nodes with lower utilization and more headroom
- Cost-efficiency mode: packs workloads tightly while avoiding hot nodes
- L0 hypervisor awareness for KVM/z/VM nodes to detect CPU throttling
- Risk-based penalties for aggressive overcommitment scenarios

## Prerequisites

### Kubernetes Cluster

- Kubernetes version 1.20 or higher
- kubectl configured to access the cluster

### Prometheus

- Prometheus deployed in the cluster (default: `http://prometheus.monitoring.svc:9090`)
- kube-state-metrics exporter installed
- node-exporter installed on all nodes

### Required Metrics

- `node_cpu_seconds_total`
- `kube_pod_info`
- `kube_node_status_allocatable`
- `kube_pod_container_resource_requests`

## Usage

### Build Node-Aware Scheduler

```bash
cd node-aware-scheduler

go build -o scheduler main.go
