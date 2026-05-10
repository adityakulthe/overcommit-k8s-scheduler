#!/bin/bash

echo "╔════════════════════════════════════════════════════════════════╗"
echo "║    CREATING LOAD ON BAREMETAL NODE (multinode)                ║"
echo "║    Target: 22 pods, 50% CPU usage (6/12 cores)                ║"
echo "╚════════════════════════════════════════════════════════════════╝"
echo ""

# ========================================
# OPTION 1: Quick Loop Method (Recommended)
# ========================================

for i in $(seq 1 22); do
  cat <<EOF | kubectl apply -f -
apiVersion: v1
kind: Pod
metadata:
  name: load-baremetal-$(printf "%02d" $i)
  labels:
    app: baremetal-load
    inditex.com/overcommit-class: medium
spec:
  nodeSelector:
    node.type: baremetal
  containers:
  - name: cpu-consumer
    image: polinux/stress
    resources:
      limits:
        cpu: "300m"
        memory: "128Mi"
    command: ["stress"]
    args: ["--cpu", "1", "--timeout", "3600s"]
EOF
  echo "✅ Created pod $i/22"
  sleep 0.5  # Small delay to avoid overwhelming API server
done

echo ""
echo "⏳ Waiting 60 seconds for pods to start and stabilize..."
sleep 60

echo ""
echo "╔════════════════════════════════════════════════════════════════╗"
echo "║                    CURRENT CLUSTER STATUS                      ║"
echo "╚════════════════════════════════════════════════════════════════╝"
echo ""

echo "=== Pod Distribution by Node ==="
kubectl get pods -o wide --no-headers | awk '{print $7}' | sort | uniq -c | \
  awk '{printf "%-20s %s pods\n", $2, $1}'

echo ""
echo "=== First 10 Load Pods (verify placement) ==="
kubectl get pods -o wide | grep load-baremetal | head -10

echo ""
echo "=== Node CPU Usage ==="
kubectl top nodes

echo ""
echo "=== Detailed Node Metrics ==="
for node in multinode multinode-m02 multinode-m03; do
  POD_COUNT=$(kubectl get pods -o wide --field-selector spec.nodeName=$node --no-headers 2>/dev/null | wc -l)
  echo "$node: $POD_COUNT pods"
done

echo ""
echo "╔════════════════════════════════════════════════════════════════╗"
echo "║                   ✅ SETUP COMPLETE!                            ║"
echo "╠════════════════════════════════════════════════════════════════╣"
echo "║ Baremetal node should now have:                                ║"
echo "║   • 22 load pods                                               ║"
echo "║   • ~6 cores requested (22 × 270m)                             ║"
echo "║   • ~50% CPU utilization (will stabilize in 1-2 minutes)       ║"
echo "║                                                                ║"
echo "║ To clean up: kubectl delete pods -l app=baremetal-load        ║"
echo "╚════════════════════════════════════════════════════════════════╝"
