#!/bin/bash

helm uninstall k8s-overcommit-operator 2>/dev/null || true
kubectl delete -f ~/Desktop/overcommit-k8s-scheduler/k8s-overcommit-operator/overcommit-cluster.yaml 2>/dev/null || true
kubectl delete -f ~/Desktop/overcommit-k8s-scheduler/k8s-overcommit-operator/overcommit-classes.yaml 2>/dev/null || true
kubectl delete -f ~/Desktop/overcommit-k8s-scheduler/k8s-overcommit-operator/config/crd/bases/ 2>/dev/null || true
echo "Cleanup complete"
