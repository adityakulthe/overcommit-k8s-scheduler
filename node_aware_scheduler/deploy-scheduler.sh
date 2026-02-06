#!/bin/bash
set -e

WORKERS=(
  "worker-001.t42dh8ka.lnxperf.boe"
  "worker-002.t42dh8ka.lnxperf.boe"
  "worker-003.t42dh8ka.lnxperf.boe"
  "worker-004.t42dh8ka.lnxperf.boe"
)

IMAGE_NAME="localhost/node-aware-scheduler:1.0.0-s390x"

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
podman save -o /tmp/node-aware-scheduler.tar ${IMAGE_NAME}
ls -lh /tmp/node-aware-scheduler.tar

echo ""
echo "================================================"
echo "🚀 Step 3: Copying to worker nodes"
echo "================================================"
for node in "${WORKERS[@]}"; do
  echo "  → $node"
  scp /tmp/node-aware-scheduler.tar core@$node:/tmp/ &
done
wait
echo "✅ Copy complete"

echo ""
echo "================================================"
echo "📥 Step 4: Loading on worker nodes"
echo "================================================"
for node in "${WORKERS[@]}"; do
  echo "  → $node"
  ssh core@$node "sudo podman load -i /tmp/node-aware-scheduler.tar && \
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
  ssh core@$node "sudo crictl images | grep node-aware-scheduler"
done

echo ""
echo "================================================"
echo "☸️  Step 6: Deploying to Kubernetes"
echo "================================================"

# Deploy scheduler
kubectl apply -f deploy/scheduler-complete.yaml
echo "✅ Scheduler deployed"

# Wait for ready
echo ""
echo "⏳ Waiting for scheduler to be ready..."
kubectl wait --for=condition=ready pod \
  -l component=node-aware-scheduler \
  -n kube-system --timeout=180s || true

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
  echo "Last 30 lines of logs:"
  kubectl logs -n kube-system $SCHEDULER_POD --tail=30
else
  echo "⚠️  Scheduler pod not found yet. Check with:"
  echo "   kubectl get pods -n kube-system | grep node-aware"
fi

echo ""
echo "================================================"
echo "✅ DEPLOYMENT COMPLETE!"
echo "================================================"
echo ""
echo "Next steps:"
echo "1. Verify Prometheus is accessible:"
echo "   kubectl get svc -A | grep prometheus"
echo ""
echo "2. Test the scheduler:"
echo "   kubectl apply -f test-pod.yaml"
echo ""
echo "3. Check scheduler decisions:"
echo "   kubectl get events -A --sort-by='.lastTimestamp' | grep node-aware"
