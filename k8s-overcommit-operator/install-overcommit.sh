#!/bin/bash
set -e

echo "Installing K8S Overcommit Operator"
echo "==================================="

# Step 1: Check if s390x images are loaded on worker nodes
echo "Checking s390x image distribution..."
IMAGES_MISSING=false
for node in worker-001.t42dh8ka.lnxperf.boe worker-002.t42dh8ka.lnxperf.boe worker-003.t42dh8ka.lnxperf.boe worker-004.t42dh8ka.lnxperf.boe; do
  if ! ssh -o StrictHostKeyChecking=no -o ConnectTimeout=5 core@$node "sudo crictl images 2>/dev/null | grep -q k8s-overcommit-operator" 2>/dev/null; then
    echo "⚠️  Image not found on $node"
    IMAGES_MISSING=true
  fi
done

if [ "$IMAGES_MISSING" = true ]; then
  echo ""
  echo "ERROR: s390x images not loaded on all worker nodes!"
  echo ""
  echo "Run these commands first:"
  echo "  podman save localhost/k8s-overcommit-operator:1.1.1-s390x -o /tmp/overcommit-operator.tar"
  echo "  for node in worker-001.t42dh8ka.lnxperf.boe worker-002.t42dh8ka.lnxperf.boe worker-003.t42dh8ka.lnxperf.boe worker-004.t42dh8ka.lnxperf.boe; do"
  echo "    scp /tmp/overcommit-operator.tar core@\$node:/tmp/ &"
  echo "  done"
  echo "  wait"
  echo "  for node in worker-001.t42dh8ka.lnxperf.boe worker-002.t42dh8ka.lnxperf.boe worker-003.t42dh8ka.lnxperf.boe worker-004.t42dh8ka.lnxperf.boe; do"
  echo "    ssh core@\$node 'sudo podman load -i /tmp/overcommit-operator.tar && sudo podman push localhost/k8s-overcommit-operator:1.1.1-s390x containers-storage:localhost/k8s-overcommit-operator:1.1.1-s390x' &"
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

# Step 3: Auto-find the k8s-overcommit-operator directory
SCRIPT_DIR=$(dirname "$(readlink -f "$0")")
cd "$SCRIPT_DIR" || {
    echo "Error: Could not locate k8s-overcommit-operator directory"
    exit 1
}

# Step 4: Create/prepare namespace for s390x deployment
if kubectl get namespace k8s-overcommit &>/dev/null; then
    echo "Namespace k8s-overcommit exists, cleaning up..."
    helm uninstall k8s-overcommit-operator -n k8s-overcommit 2>/dev/null || true
    kubectl delete namespace k8s-overcommit --force --grace-period=0 2>/dev/null || true
    sleep 3
fi

echo "Creating namespace k8s-overcommit..."
kubectl create namespace k8s-overcommit
kubectl label namespace k8s-overcommit app.kubernetes.io/managed-by=Helm
kubectl annotate namespace k8s-overcommit meta.helm.sh/release-name=k8s-overcommit-operator
kubectl annotate namespace k8s-overcommit meta.helm.sh/release-namespace=k8s-overcommit

# Step 5: Apply CRDs
echo "Installing operator..."
kubectl apply -f config/crd/bases/ 2>/dev/null | grep -i created || echo "CRDs ready"

# Step 6: Configure deployment for s390x
if ! grep -q "imagePullPolicy:" chart/templates/03-deployment.yaml; then
  echo "Configuring s390x image settings..."
  sed -i '/image: {{ .Values.deployment.image.registry/a\          imagePullPolicy: IfNotPresent' chart/templates/03-deployment.yaml
fi

# Step 7: Install with Helm using s390x image
helm install k8s-overcommit-operator chart/ \
  --namespace k8s-overcommit \
  --set deployment.image.registry=localhost \
  --set deployment.image.image=k8s-overcommit-operator \
  --set deployment.image.tag=1.1.1-s390x \
  --wait \
  --timeout=10m 2>/dev/null || {
    echo "Helm install failed, trying upgrade..."
    helm upgrade k8s-overcommit-operator chart/ \
      --namespace k8s-overcommit \
      --set deployment.image.registry=localhost \
      --set deployment.image.image=k8s-overcommit-operator \
      --set deployment.image.tag=1.1.1-s390x \
      --wait \
      --timeout=10m
  }
echo "Operator installed"

# Step 8: Wait for operator to be ready
echo "Waiting for operator pod..."
kubectl wait --for=condition=Ready --timeout=120s pod -l app=k8s-overcommit-operator -n k8s-overcommit 2>/dev/null || {
  echo "⚠️  Warning: Operator pod not ready yet"
  kubectl get pods -n k8s-overcommit
}

# Step 9: Apply configurations
echo "Applying configurations..."
kubectl apply -f overcommit-cluster.yaml >/dev/null
kubectl apply -f overcommit-classes.yaml >/dev/null
echo "Configuration applied"

# Step 10: Wait for webhooks to be ready
echo "Waiting for webhook pods..."
sleep 10
kubectl wait --for=condition=Ready --timeout=120s pod -l app.kubernetes.io/component=webhook -n k8s-overcommit 2>/dev/null || true

echo ""
echo "Status:"
kubectl get overcommit
kubectl get overcommitclass
echo ""
echo "Operator Pods:"
kubectl get pods -n k8s-overcommit
echo ""
echo "Installation complete. Deploy pods with:"
echo "  kubectl apply -f test-overcommit-high.yaml"
