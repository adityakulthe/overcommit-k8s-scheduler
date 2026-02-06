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
podman build -t ${IMAGE_NAME} \
  --build-arg TARGETOS=linux \
  --build-arg TARGETARCH=s390x \
  -f Dockerfile .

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
  ssh core@$node "sudo crictl images | grep node-aware-scheduler" || echo "  Not found on $node"
done

echo ""
echo "================================================"
echo "☸️  Step 6: Deploying to Kubernetes"
echo "================================================"

# Check if deployment exists and delete if needed
if kubectl get deployment node-aware-scheduler -n kube-system &>/dev/null; then
  echo "⚠️  Existing deployment found, deleting..."
  kubectl delete deployment node-aware-scheduler -n kube-system --grace-period=0 --force
  sleep 5
fi

kubectl apply -f deploy/scheduler-complete.yaml
echo "✅ Scheduler deployed"

echo ""
echo "⏳ Waiting for scheduler to be ready..."
kubectl wait --for=condition=ready pod \
  -l component=node-aware-scheduler \
  -n kube-system --timeout=180s || {
  echo "⚠️  Timeout waiting for pod. Checking status..."
  kubectl get pods -n kube-system | grep node-aware-scheduler
  kubectl describe pod -n kube-system -l component=node-aware-scheduler | tail -30
}

echo ""
echo "================================================"
echo "📊 Step 7: Checking deployment status"
echo "================================================"
kubectl get pods -n kube-system | grep node-aware-scheduler

echo ""
echo "================================================"
echo "📝 Step 8: Checking logs"
echo "================================================"
SCHEDULER_POD=$(kubectl get pod -n kube-system -l component=node-aware-scheduler -o jsonpath='{.items[0].metadata.name}' 2>/dev/null || echo "")

if [ -n "$SCHEDULER_POD" ]; then
  echo "Scheduler pod: $SCHEDULER_POD"
  echo ""
  echo "Last 50 lines of logs:"
  kubectl logs -n kube-system $SCHEDULER_POD --tail=50 || echo "⚠️  Could not get logs yet"
else
  echo "⚠️  Scheduler pod not found. Check with:"
  echo "   kubectl get pods -n kube-system -l component=node-aware-scheduler"
  echo "   kubectl describe pod -n kube-system -l component=node-aware-scheduler"
fi

echo ""
echo "================================================"
echo "✅ DEPLOYMENT COMPLETE!"
echo "================================================"
echo ""
echo "Verify Prometheus connectivity:"
echo "  kubectl get svc -A | grep prometheus"
echo ""
echo "Test the scheduler:"
echo "  kubectl apply -f test-pod.yaml"
echo ""
echo "Monitor scheduling:"
echo "  kubectl get pods -n test-scheduler -o wide -w"
