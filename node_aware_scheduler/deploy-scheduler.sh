#!/bin/bash
set -e

WORKERS=(
  "worker-001.t42dh8ka.lnxperf.boe"
  "worker-002.t42dh8ka.lnxperf.boe"
  "worker-003.t42dh8ka.lnxperf.boe"
  "worker-004.t42dh8ka.lnxperf.boe"
)

IMAGE_NAME="localhost/node-aware-scheduler:1.0.0-s390x"
TAR_FILE="/tmp/node-aware-scheduler.tar"

echo "================================================"
echo "🏗️  Step 1: Building node-aware-scheduler"
echo "================================================"

# Clean old images
podman rmi ${IMAGE_NAME} 2>/dev/null || true

# Build new image
podman build -t ${IMAGE_NAME} \
  --build-arg TARGETOS=linux \
  --build-arg TARGETARCH=s390x \
  -f Dockerfile . --no-cache

echo ""
echo "================================================"
echo "📦 Step 2: Saving image to tar"
echo "================================================"

# Remove old tar if exists
rm -f ${TAR_FILE}

podman save -o ${TAR_FILE} ${IMAGE_NAME}
ls -lh ${TAR_FILE}

echo ""
echo "================================================"
echo "🚀 Step 3: Copying to worker nodes"
echo "================================================"
for node in "${WORKERS[@]}"; do
  echo "  → $node"
  scp ${TAR_FILE} core@$node:/tmp/ &
done
wait
echo "✅ Copy complete"

echo ""
echo "================================================"
echo "📥 Step 4: Loading on worker nodes"
echo "================================================"
for node in "${WORKERS[@]}"; do
  echo "  → $node"
  ssh core@$node "sudo podman load -i ${TAR_FILE} && \
                  sudo podman push ${IMAGE_NAME} \
                  containers-storage:${IMAGE_NAME}" &
done
wait
echo "✅ Load complete"

echo ""
echo "================================================"
echo "🔍 Step 5: Verifying images on nodes"
echo "================================================"
for node in "${WORKERS[@]}"; do
  echo "=== $node ==="
  ssh core@$node "sudo crictl images | grep 'node-aware-scheduler.*1.0.0-s390x'" || echo "  ⚠️  Not found on $node"
done

echo ""
echo "================================================"
echo "☸️  Step 6: Deploying to Kubernetes"
echo "================================================"

# Delete existing deployment if exists
kubectl delete deployment node-aware-scheduler -n kube-system --ignore-not-found=true
kubectl delete configmap node-aware-scheduler-config -n kube-system --ignore-not-found=true
kubectl delete clusterrolebinding node-aware-scheduler-as-kube-scheduler --ignore-not-found=true
kubectl delete clusterrolebinding node-aware-scheduler-as-volume-scheduler --ignore-not-found=true
kubectl delete rolebinding node-aware-scheduler-extension-apiserver -n kube-system --ignore-not-found=true
kubectl delete serviceaccount node-aware-scheduler -n kube-system --ignore-not-found=true

sleep 5

# Deploy fresh
kubectl apply -f deploy/scheduler-complete.yaml
echo "✅ Scheduler deployed"

echo ""
echo "⏳ Waiting for scheduler to be ready..."
sleep 10

kubectl wait --for=condition=ready pod \
  -l component=node-aware-scheduler \
  -n kube-system --timeout=180s || {
  echo ""
  echo "⚠️  Pod not ready yet. Checking status..."
  kubectl get pods -n kube-system | grep node-aware-scheduler
  echo ""
  echo "Detailed status:"
  kubectl describe pod -n kube-system -l component=node-aware-scheduler | tail -50
}

echo ""
echo "================================================"
echo "📊 Deployment Status"
echo "================================================"
kubectl get pods -n kube-system -l component=node-aware-scheduler -o wide

echo ""
echo "================================================"
echo "📝 Checking Logs"
echo "================================================"
SCHEDULER_POD=$(kubectl get pod -n kube-system -l component=node-aware-scheduler -o jsonpath='{.items[0].metadata.name}' 2>/dev/null || echo "")

if [ -n "$SCHEDULER_POD" ]; then
  echo "Scheduler pod: $SCHEDULER_POD"
  echo ""
  kubectl logs -n kube-system $SCHEDULER_POD --tail=50 2>&1 || {
    echo "Cannot get logs yet. Checking pod status:"
    kubectl describe pod -n kube-system $SCHEDULER_POD | grep -A 10 "Events:"
  }
else
  echo "⚠️  Scheduler pod not found"
  kubectl get pods -n kube-system | grep node-aware
fi

echo ""
echo "================================================"
echo "✅ DEPLOYMENT COMPLETE!"
echo "================================================"
