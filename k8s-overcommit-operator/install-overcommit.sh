#!/bin/bash
set -e

echo "Installing K8S Overcommit Operator"
echo "===================================}"

# Build the operator image if missing
if ! podman image exists localhost/k8s-overcommit-operator:1.1.1-s390x; then
  echo "Building s390x operator image..."
  podman build --platform linux/s390x -t localhost/k8s-overcommit-operator:1.1.1-s390x .
fi

# Save image to tar
echo "Saving image to tar..."
podman save localhost/k8s-overcommit-operator:1.1.1-s390x -o /tmp/overcommit-operator.tar

WORKERS="worker-001.t42dh8ka.lnxperf.boe worker-002.t42dh8ka.lnxperf.boe worker-003.t42dh8ka.lnxperf.boe worker-004.t42dh8ka.lnxperf.boe"

# Distribute to workers
echo "Copying image to worker nodes..."
for node in $WORKERS; do
  scp /tmp/overcommit-operator.tar core@$node:/tmp/ &
done
wait

# Load and push on workers
echo "Loading image on worker nodes..."
for node in $WORKERS; do
  ssh -o StrictHostKeyChecking=no core@$node "sudo podman load -i /tmp/overcommit-operator.tar && sudo podman push localhost/k8s-overcommit-operator:1.1.1-s390x containers-storage:localhost/k8s-overcommit-operator:1.1.1-s390x" &
done
wait

# Verify images loaded
echo "Verifying images on workers..."
for node in $WORKERS; do
  if ssh -o StrictHostKeyChecking=no core@$node "sudo crictl images 2>/dev/null | grep -q k8s-overcommit-operator"; then
    echo "Image OK on $node"
  else
    echo "ERROR: Image missing on $node"
    exit 1
  fi
done
echo "Images ready on all nodes"

# Install cert-manager if missing
if ! kubectl get namespace cert-manager &>/dev/null; then
  echo "Installing cert-manager..."
  kubectl apply -f https://github.com/cert-manager/cert-manager/releases/download/v1.14.2/cert-manager.yaml >/dev/null
  kubectl wait --for=condition=Available --timeout=300s deployment/cert-manager deployment/cert-manager-webhook -n cert-manager 2>/dev/null || true
  echo "cert-manager ready"
else
  echo "cert-manager already installed"
fi

# Ensure we're in repo dir
SCRIPT_DIR=$(dirname "$(readlink -f "$0")")
cd "$SCRIPT_DIR" || {
  echo "Error: Could not locate k8s-overcommit-operator directory"
  exit 1
}

# Cleanup existing namespace
if kubectl get namespace k8s-overcommit &>/dev/null; then
  echo "Cleaning up existing k8s-overcommit namespace..."
  helm uninstall k8s-overcommit-operator -n k8s-overcommit 2>/dev/null || true
  kubectl delete namespace k8s-overcommit --force --grace-period=0 2>/dev/null || true
  sleep 5
fi

# Create namespace
echo "Creating k8s-overcommit namespace..."
kubectl create namespace k8s-overcommit
kubectl label namespace k8s-overcommit app.kubernetes.io/managed-by=Helm
kubectl annotate namespace k8s-overcommit meta.helm.sh/release-name=k8s-overcommit-operator
kubectl annotate namespace k8s-overcommit meta.helm.sh/release-namespace=k8s-overcommit

# Install CRDs
echo "Installing CRDs..."
kubectl apply -f config/crd/bases/ >/dev/null || true
echo "CRDs ready"

# Patch deployment template for local images
if ! grep -q "imagePullPolicy:" chart/templates/03-deployment.yaml; then
  echo "Patching deployment for local images..."
  sed -i '/image: {{ .Values.deployment.image.registry/a\          imagePullPolicy: IfNotPresent' chart/templates/03-deployment.yaml
fi

# Helm install/upgrade
echo "Installing operator via Helm..."
helm install k8s-overcommit-operator chart/ \
  --namespace k8s-overcommit \
  --set deployment.image.registry=localhost \
  --set deployment.image.image=k8s-overcommit-operator \
  --set deployment.image.tag=1.1.1-s390x \
  --wait \
  --timeout=10m 2>/dev/null || {
  echo "Helm install failed, upgrading..."
  helm upgrade k8s-overcommit-operator chart/ \
    --namespace k8s-overcommit \
    --set deployment.image.registry=localhost \
    --set deployment.image.image=k8s-overcommit-operator \
    --set deployment.image.tag=1.1.1-s390x \
    --wait \
    --timeout=10m
}

echo "Operator deployed"

# Wait for operator pod
echo "Waiting for operator pod..."
kubectl wait --for=condition=Ready --timeout=120s pod -l app=k8s-overcommit-operator -n k8s-overcommit 2>/dev/null || {
  echo "Warning: Operator pod not fully ready, checking status:"
  kubectl get pods -n k8s-overcommit
}

# Apply configs
echo "Applying overcommit configurations..."
kubectl apply -f overcommit-cluster.yaml >/dev/null
kubectl apply -f overcommit-classes.yaml >/dev/null
echo "Configurations applied"

# Wait for webhook
sleep 10
kubectl wait --for=condition=Ready --timeout=120s pod -l app.kubernetes.io/component=webhook -n k8s-overcommit 2>/dev/null || true

# Status
echo ""
echo "Overcommit status:"
kubectl get overcommit
echo "OvercommitClass status:"
kubectl get overcommitclass
echo ""
echo "Operator pods:"
kubectl get pods -n k8s-overcommit
echo ""
echo "Installation complete!"
echo "Test with: kubectl apply -f test-overcommit-high.yaml"
