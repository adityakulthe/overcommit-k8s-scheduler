#!/bin/bash
# =============================================================
# setup-monitoring.sh
#
# Deploys the full monitoring stack for the node-aware scheduler.
# Run this after editing the cluster-monitoring-config ConfigMap
# in monitoring-setup.yaml.
#
# Usage: ./setup-monitoring.sh
# =============================================================
set -e

echo ""
echo "Monitoring Stack Setup"
echo "======================================================"

# Read configuration from the ConfigMap
BASTION_IP=$(oc -n monitoring get configmap cluster-monitoring-config \
  -o jsonpath='{.data.bastion_ip}' 2>/dev/null || echo "")
HYPTOP_PORT=$(oc -n monitoring get configmap cluster-monitoring-config \
  -o jsonpath='{.data.hyptop_port}' 2>/dev/null || echo "9102")
NODE_EXPORTER_PORT=$(oc -n monitoring get configmap cluster-monitoring-config \
  -o jsonpath='{.data.node_exporter_port}' 2>/dev/null || echo "9101")

if [ -z "$BASTION_IP" ]; then
  echo ""
  echo "ERROR: cluster-monitoring-config not found."
  echo "Please apply monitoring-setup.yaml first:"
  echo "  oc apply -f monitoring-setup.yaml"
  exit 1
fi

echo "Bastion IP        : $BASTION_IP"
echo "Hyptop port       : $HYPTOP_PORT"
echo "Node exporter port: $NODE_EXPORTER_PORT"
echo ""

# Apply the full monitoring stack, substituting the bastion address
echo "Applying monitoring-setup.yaml..."
sed "s/BASTION_IP:HYPTOP_PORT/${BASTION_IP}:${HYPTOP_PORT}/g" \
  monitoring-setup.yaml | oc apply -f -
echo ""

# Grant the SCC so node-exporter can read host metrics
echo "Granting SCC to node-exporter service account..."
oc adm policy add-scc-to-user node-exporter-scc \
  -z node-exporter -n monitoring 2>/dev/null || true
echo ""

# Read node-to-LPAR and node-type mappings from the ConfigMap
NODE_LPAR_MAP=$(oc -n monitoring get configmap cluster-monitoring-config \
  -o jsonpath='{.data.node_lpar_map}')
NODE_TYPE_MAP=$(oc -n monitoring get configmap cluster-monitoring-config \
  -o jsonpath='{.data.node_type_map}')

# Apply l0-hypervisor-host labels to each node
echo "Labeling nodes with their hypervisor LPAR..."
while IFS='=' read -r node lpar; do
  [ -z "$node" ] && continue
  node=$(echo "$node" | tr -d ' ')
  lpar=$(echo "$lpar" | tr -d ' ')
  echo "  $node -> l0-hypervisor-host=$lpar"
  oc label node "$node" l0-hypervisor-host="$lpar" --overwrite 2>/dev/null || \
    echo "  WARNING: node $node not found, skipping"
done <<< "$NODE_LPAR_MAP"
echo ""

# Apply node.type labels to each node
echo "Labeling nodes with their type (baremetal/zvm/kvm)..."
while IFS='=' read -r node ntype; do
  [ -z "$node" ] && continue
  node=$(echo "$node" | tr -d ' ')
  ntype=$(echo "$ntype" | tr -d ' ')
  echo "  $node -> node.type=$ntype"
  oc label node "$node" node.type="$ntype" --overwrite 2>/dev/null || \
    echo "  WARNING: node $node not found, skipping"
done <<< "$NODE_TYPE_MAP"
echo ""

# Build the LPAR_NODE_MAP python dictionary from the ConfigMap data
echo "Generating hyptop exporter config..."

declare -A LPAR_NODES
declare -A LPAR_TYPES

while IFS='=' read -r node lpar; do
  [ -z "$node" ] && continue
  node=$(echo "$node" | tr -d ' ')
  lpar=$(echo "$lpar" | tr -d ' ')
  if [ -n "${LPAR_NODES[$lpar]+x}" ]; then
    LPAR_NODES[$lpar]="${LPAR_NODES[$lpar]}, \"$node\""
  else
    LPAR_NODES[$lpar]="\"$node\""
  fi
done <<< "$NODE_LPAR_MAP"

while IFS='=' read -r node ntype; do
  [ -z "$node" ] && continue
  node=$(echo "$node" | tr -d ' ')
  ntype=$(echo "$ntype" | tr -d ' ')
  while IFS='=' read -r n l; do
    [ -z "$n" ] && continue
    n=$(echo "$n" | tr -d ' ')
    l=$(echo "$l" | tr -d ' ')
    if [ "$n" = "$node" ]; then
      LPAR_TYPES[$l]="$ntype"
    fi
  done <<< "$NODE_LPAR_MAP"
done <<< "$NODE_TYPE_MAP"

LPAR_DICT_PY="{"
for lpar in "${!LPAR_NODES[@]}"; do
  ntype="${LPAR_TYPES[$lpar]:-baremetal}"
  nodes="${LPAR_NODES[$lpar]}"
  LPAR_DICT_PY="${LPAR_DICT_PY}
    \"${lpar}\": {\"type\": \"${ntype}\", \"nodes\": [${nodes}]},"
done
LPAR_DICT_PY="${LPAR_DICT_PY}
}"

# Write the hyptop exporter script to the bastion
cat > /opt/hyptop-exporter.py << PYEOF
#!/usr/bin/env python3
# hyptop-exporter.py
# Reads LPAR CPU metrics from hyptop and exposes them to Prometheus.
# Runs on the bastion host where hyptop is available.

import subprocess, time
from http.server import HTTPServer, BaseHTTPRequestHandler
from threading import Thread

PORT = ${HYPTOP_PORT}
INTERVAL = 10

# Map of LPAR names to the Kubernetes nodes that run on them.
# This is generated automatically from cluster-monitoring-config.
LPAR_NODE_MAP = ${LPAR_DICT_PY}

metrics_cache = ""

def collect():
    global metrics_cache
    while True:
        try:
            result = subprocess.run(
                ["hyptop", "-b", "-d", "5", "-n", "1", "-f", "#,T,c,e,m", "-S", "c"],
                capture_output=True, text=True, timeout=15)
            data = {}
            for line in result.stdout.split('\\n'):
                parts = line.split()
                if len(parts) >= 4 and parts[0].upper() in LPAR_NODE_MAP:
                    try:
                        cores    = float(parts[1])
                        core_pct = float(parts[3])
                        # Normalize to 0-100% by dividing total core% by number of cores
                        data[parts[0].upper()] = round(min(core_pct / cores, 100.0), 2)
                    except ValueError:
                        pass
            lines = [
                "# HELP hyptop_lpar_cpu_utilization LPAR CPU utilization percentage (normalized 0-100)",
                "# TYPE hyptop_lpar_cpu_utilization gauge"
            ]
            for lpar, cpu in data.items():
                info = LPAR_NODE_MAP[lpar]
                for node in info['nodes']:
                    lines.append(
                        f'hyptop_lpar_cpu_utilization{{lpar="{lpar}",node="{node}",type="{info["type"]}"}} {cpu}'
                    )
            metrics_cache = '\\n'.join(lines) + '\\n'
            print(f"[{time.strftime('%H:%M:%S')}] collected: {data}")
        except Exception as e:
            print(f"[ERROR] {e}")
        time.sleep(INTERVAL)

class Handler(BaseHTTPRequestHandler):
    def log_message(self, *a): pass
    def do_GET(self):
        if self.path in ('/metrics', '/'):
            self.send_response(200)
            self.send_header('Content-type', 'text/plain')
            self.end_headers()
            self.wfile.write(metrics_cache.encode())
        else:
            self.send_error(404)

Thread(target=collect, daemon=True).start()
print(f"Hyptop exporter listening on :{PORT}")
HTTPServer(('0.0.0.0', PORT), Handler).serve_forever()
PYEOF

# Restart the hyptop exporter
kill $(cat /var/run/hyptop-exporter.pid 2>/dev/null) 2>/dev/null || true
nohup python3 /opt/hyptop-exporter.py > /var/log/hyptop-exporter.log 2>&1 &
echo $! > /var/run/hyptop-exporter.pid
echo "Hyptop exporter started (PID $(cat /var/run/hyptop-exporter.pid))"

# Open firewall port for hyptop exporter
firewall-cmd --permanent --add-port=${HYPTOP_PORT}/tcp >/dev/null 2>&1 || true
firewall-cmd --reload >/dev/null 2>&1 || true
echo "Firewall port ${HYPTOP_PORT} opened"
echo ""

# Wait for pods to become ready
echo "Waiting for node-exporter pods to be ready..."
oc -n monitoring rollout status daemonset/node-exporter --timeout=120s

echo ""
echo "Waiting for Prometheus to be ready..."
oc -n monitoring rollout status deployment/prometheus --timeout=120s

# Reload Prometheus to pick up the new config
echo ""
echo "Reloading Prometheus configuration..."
PROM_POD=$(oc -n monitoring get pod -l app=prometheus -o jsonpath='{.items[0].metadata.name}')
oc -n monitoring exec "$PROM_POD" -- wget -qO- --post-data='' http://localhost:9090/-/reload
echo "Done."

# Wait for metrics to populate then verify
echo ""
echo "Waiting 20 seconds for metrics to populate..."
sleep 20

echo ""
echo "Checking that all required metrics are present in Prometheus..."
SCHED_POD=$(oc -n kube-system get pod -l app=node-aware-scheduler \
  -o jsonpath='{.items[0].metadata.name}' 2>/dev/null || \
  oc -n kube-system get pods | grep node-aware-scheduler | awk '{print $1}' | head -1)

if [ -n "$SCHED_POD" ]; then
  oc -n kube-system exec "$SCHED_POD" -- \
    wget -qO- 'http://prometheus.monitoring.svc:9090/api/v1/label/__name__/values' | \
    python3 -c "
import sys, json
names = json.load(sys.stdin)['data']
required = [
    'node_cpu_seconds_total',
    'kube_node_status_allocatable',
    'kube_pod_info',
    'kube_pod_container_resource_requests',
    'hyptop_lpar_cpu_utilization'
]
all_ok = True
for m in required:
    ok = m in names
    status = 'OK    ' if ok else 'MISSING'
    print(f'  {status}  {m}')
    if not ok:
        all_ok = False
if all_ok:
    print('')
    print('  All metrics present. Scheduler is ready.')
else:
    print('')
    print('  Some metrics are missing. Check the logs above for errors.')
"
else
  echo "  Scheduler pod not found - verify metrics manually."
fi

echo ""
echo "======================================================"
echo "Setup complete"
echo "======================================================"
echo ""
echo "  node-exporter pods:"
oc -n monitoring get pods -l app=node-exporter
echo ""
echo "  Hyptop exporter : http://${BASTION_IP}:${HYPTOP_PORT}/metrics"
echo "  Prometheus      : http://prometheus.monitoring.svc:9090"
echo ""
echo "  To redeploy after config changes, just run this script again."
echo "======================================================"
