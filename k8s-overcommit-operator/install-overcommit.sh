#!/bin/bash
set -e

echo "Installing K8S Overcommit Operator (s390x Custom Build)"
echo "========================================================="

# Step 1: Check if images are loaded on worker nodes
echo "Checking if images are loaded on worker nodes..."
IMAGES_READY=true
for node in worker-001.t42dh8ka.lnxperf.boe worker-002.t42dh8ka.lnxperf.boe worker-003.t42dh8ka.lnxperf.boe worker-004.t42dh8ka.lnxperf.boe; do
  if ! ssh -o StrictHostKeyChecking=no core@$node "sudo crictl images 2>/dev/null | grep -q k8s-overcommit-operator"; then
    echo "  Warning: Image not found on $node"
    IMAGES_READY=false
  fi
done

if [ "$IMAGES_READY" = false ]; then
  echo ""
  echo "ERROR: Images not loaded on all nodes!"
  echo "Run this first:"
  echo ""
  echo "  podman save localhost/k8s-overcommit-operator:1.1.1-s390x -o /tmp/overcommit-operator.tar"
  echo "  for node in worker-001.t42dh8ka.lnxperf.boe worker-002.t42dh8ka.lnxperf.boe worker-003.t42dh8ka.lnxperf.boe worker-004.t42dh8ka.lnxperf.boe; do"
  echo "    scp /tmp/overcommit-operator.tar core@\$node:/tmp/ &"
  echo "  done"
  echo "  wait"
  echo "  for node in worker-001.t42dh8ka.lnxperf.boe worker-002.t42dh8ka.lnxperf.boe worker-003.t42dh8ka.lnxperf.boe worker-004.t42dh8ka.lnxperf.boe; do"
  echo "    ssh core@\$node \"sudo podman load -i /tmp/overcommit-operator.tar && sudo podman push localhost/k8s-overcommit-operator:1.1.1-s390x containers-storage:localhost/k8s-overcommit-operator:1.1.1-s390x\" &"
  echo "  done"
  echo "  wait"
  echo ""
  exit 1
fi

echo "✅ Images loaded on all worker nodes"

# Step 2: Install cert-manager
if ! kubectl get namespace cert-manager &>/dev/null; then
    echo "Installing cert-manager..."
    kubectl apply -f https://github.com/cert-manager/cert-manager/releases/download/v1.14.2/cert-manager.yaml >/dev/null
    kubectl wait --for=condition=Available --timeout=300s deployment/cert-manager deployment/cert-manager-webhook -n cert-manager 2>/dev/null
    echo "cert-manager ready"
else
    echo "cert-manager already installed"
fi

# Step 3: Find script directory
SCRIPT_DIR=$(dirname "$(readlink -f "$0")")
cd "$SCRIPT_DIR" || {
    echo "Error: Could not locate k8s-overcommit-operator directory"
    exit 1
}

# Step 4: Clean up any previous failed installations
echo "Cleaning up previous installations..."
helm uninstall k8s-overcommit-operator -n k8s-overcommit 2>/dev/null || true
kubectl delete namespace k8s-overcommit --force --grace-period=0 2>/dev/null || true
sleep 3

# Step 5: Create and prepare namespace
echo "Creating namespace k8s-overcommit..."
kubectl create namespace k8s-overcommit
kubectl label namespace k8s-overcommit app.kubernetes.io/managed-by=Helm
kubectl annotate namespace k8s-overcommit meta.helm.sh/release-name=k8s-overcommit-operator
kubectl annotate namespace k8s-overcommit meta.helm.sh/release-namespace=k8s-overcommit

# Step 6: Apply CRDs
echo "Applying CRDs..."
kubectl apply -f config/crd/bases/ 2>/dev/null | grep -i created || echo "CRDs ready"

# Step 7: Update deployment template for s390x
echo "Configuring deployment for s390x..."
if ! grep -q "imagePullPolicy:" chart/templates/03-deployment.yaml; then
  sed -i '/image: {{ .Values.deployment.image.registry/a\          imagePullPolicy: IfNotPresent' chart/templates/03-deployment.yaml
fi

# Step 8: Install operator with Helm (using custom s390x image)
echo "Installing operator with custom s390x image..."
helm install k8s-overcommit-operator ./chart \
  --namespace k8s-overcommit \
  --set deployment.image.registry=localhost \
  --set deployment.image.image=k8s-overcommit-operator \
  --set deployment.image.tag=1.1.1-s390x \
  --wait \
  --timeout=10m

echo "Operator installed"

# Step 9: Wait for operator pod to be ready
echo "Waiting for operator pod to be ready..."
kubectl wait --for=condition=Ready --timeout=300s pod -l app=k8s-overcommit-operator -n k8s-overcommit 2>/dev/null || {
  echo "  Warning: Operator pod not ready yet. Checking status..."
  kubectl get pods -n k8s-overcommit
  kubectl describe pod -l app=k8s-overcommit-operator -n k8s-overcommit | tail -20
}

# Step 10: Apply configurations
echo "Applying configurations..."
kubectl apply -f overcommit-cluster.yaml >/dev/null
kubectl apply -f overcommit-classes.yaml >/dev/null
echo "Configuration applied"

echo ""
echo "================================"
echo "Installation Status:"
echo "================================"
echo ""
echo "Operator Pod:"
kubectl get pods -n k8s-overcommit -o wide
echo ""
echo "Overcommit Resources:"
kubectl get overcommit
echo ""
echo "OvercommitClass Resources:"
kubectl get overcommitclass
echo ""
echo "================================"
echo " Installation complete!"
echo "================================"
echo ""
echo "Deploy test pods with:"
echo "  kubectl apply -f test-overcommit-high.yaml"
echo ""
echo "Monitor operator logs:"
echo "  kubectl logs -n k8s-overcommit -l app=k8s-overcommit-operator -f"
