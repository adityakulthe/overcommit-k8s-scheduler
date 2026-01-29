#!/bin/bash
set -e

echo "Installing K8S Overcommit Operator"
echo "==================================="

if ! kubectl get namespace cert-manager &>/dev/null; then
    echo "Installing cert-manager..."
    kubectl apply -f https://github.com/cert-manager/cert-manager/releases/download/v1.14.2/cert-manager.yaml >/dev/null
    kubectl wait --for=condition=Available --timeout=300s deployment/cert-manager deployment/cert-manager-webhook -n cert-manager 2>/dev/null
    echo "cert-manager ready"
else
    echo "cert-manager already installed"
fi

# Auto-find the k8s-overcommit-operator directory
SCRIPT_DIR=$(dirname "$(readlink -f "$0")")
cd "$SCRIPT_DIR" || {
    echo "Error: Could not locate k8s-overcommit-operator directory"
    exit 1
}

echo "Installing operator..."
kubectl apply -f config/crd/bases/ 2>/dev/null | grep -i created || echo "CRDs ready"
helm install k8s-overcommit-operator chart/ --wait --timeout=2m 2>/dev/null || helm upgrade k8s-overcommit-operator chart/ --wait --timeout=2m
echo "Operator installed"

echo "Applying configurations..."
kubectl apply -f overcommit-cluster.yaml >/dev/null
kubectl apply -f overcommit-classes.yaml >/dev/null
echo "Configuration applied"

echo ""
echo "Status:"
kubectl get overcommit
kubectl get overcommitclass
echo ""
echo "Installation complete. Deploy pods with:"
echo "  kubectl apply -f test-overcommit-high.yaml"
