#!/usr/bin/env python3
"""
Hyptop Prometheus Exporter for Kubernetes Scheduler
Reads node labels, discovers LPARs, collects hyptop metrics, exposes to Prometheus
Uses nsenter to execute hyptop on host when running in container
"""

import subprocess
import time
from http.server import HTTPServer, BaseHTTPRequestHandler
from kubernetes import client, config
from threading import Thread

# Configuration
PROMETHEUS_PORT = 9101
HYPTOP_INTERVAL = 30  # seconds
K8S_LABEL_ZVM_LPAR = "zvm.ibm.com/hostlpar"
K8S_LABEL_KVM_LPAR = "kvm.ibm.com/hostlpar"
K8S_LABEL_BAREMETAL_LPAR = "baremetal.ibm.com/lpar"
K8S_LABEL_NODE_TYPE = "node.type"

class HyptopCollector:
    def __init__(self):
        # Load Kubernetes config
        try:
            config.load_incluster_config()  # If running in cluster
            self.in_container = True
            print("[INFO] Running in cluster mode")
        except:
            config.load_kube_config()  # If running on bastion with kubeconfig
            self.in_container = False
            print("[INFO] Running in bastion mode")
        
        self.v1 = client.CoreV1Api()
        self.metrics_cache = ""
        self.lpar_to_nodes = {}  # Map LPAR -> list of node names
        
    def discover_lpars_from_nodes(self):
        """
        Read all node labels and build map of LPARs to monitor
        Returns: dict of {lpar_name: {type: 'zvm'|'kvm', nodes: [node1, node2]}}
        """
        lpars = {}
        
        try:
            nodes = self.v1.list_node()
            
            for node in nodes.items:
                node_name = node.metadata.name
                labels = node.metadata.labels or {}
                node_type = labels.get(K8S_LABEL_NODE_TYPE, "")
                
                lpar_name = None
                
                # Check for zVM host LPAR
                if node_type == "zvm" and K8S_LABEL_ZVM_LPAR in labels:
                    lpar_name = labels[K8S_LABEL_ZVM_LPAR].upper()
                    lpar_type = "zvm"
                
                # Check for KVM host LPAR
                elif node_type == "kvm" and K8S_LABEL_KVM_LPAR in labels:
                    lpar_name = labels[K8S_LABEL_KVM_LPAR].upper()
                    lpar_type = "kvm"
                
                # Skip baremetal nodes (no hypervisor LPAR to monitor)
                elif node_type == "baremetal":
                    continue
                
                if lpar_name:
                    if lpar_name not in lpars:
                        lpars[lpar_name] = {
                            'type': lpar_type,
                            'nodes': []
                        }
                    lpars[lpar_name]['nodes'].append(node_name)
            
            print(f"[INFO] Discovered {len(lpars)} LPARs to monitor: {list(lpars.keys())}")
            for lpar, info in lpars.items():
                print(f"  {lpar} ({info['type']}): {', '.join(info['nodes'])}")
            
        except Exception as e:
            print(f"[ERROR] Failed to discover LPARs: {e}")
        
        return lpars
    
    def collect_hyptop_metrics(self, lpar_names):
        """
        Run hyptop and collect CPU metrics for specified LPARs
        Uses nsenter to run on host if in container
        Returns: dict of {lpar_name: cpu_utilization}
        """
        metrics = {}
        
        try:
            # Build hyptop command
            if self.in_container:
                # Use nsenter to escape container and run on host
                cmd = [
                    "nsenter", "-t", "1", "-m", "-u", "-i", "-n", "-p",
                    "--", "/usr/bin/hyptop", "-b", "-d", "5", "-n", "1", 
                    "-f", "#,T,c,e,m", "-S", "c"
                ]
                print("[DEBUG] Running hyptop via nsenter (container mode)")
            else:
                # Direct execution on bastion
                cmd = [
                    "hyptop", "-b", "-d", "5", "-n", "1", 
                    "-f", "#,T,c,e,m", "-S", "c"
                ]
                print("[DEBUG] Running hyptop directly (bastion mode)")
            
            # Execute hyptop
            result = subprocess.run(
                cmd,
                capture_output=True,
                text=True,
                timeout=10
            )
            
            if result.returncode != 0:
                print(f"[ERROR] hyptop exited with code {result.returncode}")
                print(f"[ERROR] stderr: {result.stderr}")
                return metrics
            
            # Parse output for target LPARs
            for line in result.stdout.split('\n'):
                parts = line.split()
                if len(parts) >= 4:
                    lpar = parts[0].upper()
                    if lpar in lpar_names:
                        try:
                            cpu_util = float(parts[3])
                            metrics[lpar] = cpu_util
                        except ValueError:
                            pass
            
            print(f"[INFO] Collected metrics for {len(metrics)} LPARs: {metrics}")
            
        except subprocess.TimeoutExpired:
            print("[ERROR] hyptop command timed out")
        except FileNotFoundError as e:
            print(f"[ERROR] Command not found: {e}")
        except Exception as e:
            print(f"[ERROR] Failed to collect hyptop metrics: {e}")
        
        return metrics
    
    def generate_prometheus_metrics(self):
        """
        Generate Prometheus-format metrics
        """
        # Discover LPARs from node labels
        lpars = self.discover_lpars_from_nodes()
        
        if not lpars:
            return "# No LPARs discovered\n"
        
        # Collect hyptop metrics
        lpar_names = list(lpars.keys())
        metrics_data = self.collect_hyptop_metrics(lpar_names)
        
        # Build Prometheus output
        output = []
        output.append("# HELP hyptop_lpar_cpu_utilization LPAR CPU utilization percentage from hyptop")
        output.append("# TYPE hyptop_lpar_cpu_utilization gauge")
        
        for lpar, cpu_util in metrics_data.items():
            lpar_info = lpars[lpar]
            for node in lpar_info['nodes']:
                # Add metric with labels: lpar, node, type
                output.append(
                    f'hyptop_lpar_cpu_utilization{{lpar="{lpar}",node="{node}",type="{lpar_info["type"]}"}} {cpu_util}'
                )
        
        return '\n'.join(output) + '\n'
    
    def update_metrics_loop(self):
        """
        Continuously update metrics every HYPTOP_INTERVAL seconds
        """
        while True:
            try:
                self.metrics_cache = self.generate_prometheus_metrics()
                print(f"[INFO] Metrics updated at {time.strftime('%Y-%m-%d %H:%M:%S')}")
            except Exception as e:
                print(f"[ERROR] Failed to update metrics: {e}")
            
            time.sleep(HYPTOP_INTERVAL)


class MetricsHandler(BaseHTTPRequestHandler):
    collector = None
    
    def log_message(self, format, *args):
        pass  # Suppress HTTP logs
    
    def do_GET(self):
        if self.path == '/metrics':
            metrics = self.collector.metrics_cache
            self.send_response(200)
            self.send_header('Content-type', 'text/plain; version=0.0.4')
            self.end_headers()
            self.wfile.write(metrics.encode())
        elif self.path == '/health':
            self.send_response(200)
            self.send_header('Content-type', 'text/plain')
            self.end_headers()
            self.wfile.write(b'OK\n')
        else:
            self.send_error(404)


def main():
    print(f"[INFO] Starting Hyptop Prometheus Exporter on port {PROMETHEUS_PORT}")
    print(f"[INFO] Metrics refresh interval: {HYPTOP_INTERVAL}s")
    
    # Initialize collector
    collector = HyptopCollector()
    MetricsHandler.collector = collector
    
    # Start metrics collection thread
    collector_thread = Thread(target=collector.update_metrics_loop, daemon=True)
    collector_thread.start()
    
    # Start HTTP server
    server = HTTPServer(('0.0.0.0', PROMETHEUS_PORT), MetricsHandler)
    print(f"[INFO] Exporter ready at http://0.0.0.0:{PROMETHEUS_PORT}/metrics")
    
    try:
        server.serve_forever()
    except KeyboardInterrupt:
        print("\n[INFO] Shutting down...")
        server.shutdown()


if __name__ == '__main__':
    main()
