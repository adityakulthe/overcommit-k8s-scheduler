#!/bin/bash
set -e

# Colors for output
RED='\033[0;31m'
GREEN='\033[0;32m'
YELLOW='\033[1;33m'
BLUE='\033[0;34m'
NC='\033[0m' # No Color

# Configuration
DOCKER_USER="adityakulthe23"
IMAGE_NAME="node-aware-scheduler"
IMAGE_TAG="0.0.2"
NAMESPACE="kube-system"

echo -e "${BLUE}========================================${NC}"
echo -e "${BLUE}Node-Aware Scheduler Deployment Script${NC}"
echo -e "${BLUE}========================================${NC}\n"

# Step 1: Build Go Binary
echo -e "${YELLOW}[1/7] Building Go binary for Linux...${NC}"
GOOS=linux GOARCH=amd64 go build -o node-aware-scheduler
if [ $? -ne 0 ]; then
    echo -e "${RED}Failed to build Go binary${NC}"
    exit 1
fi
echo -e "${GREEN}✓ Go binary built successfully${NC}\n"

# Step 2: Build Docker Image
echo -e "${YELLOW}[2/7] Building Docker image...${NC}"
docker build -t ${DOCKER_USER}/${IMAGE_NAME}:${IMAGE_TAG} .
if [ $? -ne 0 ]; then
    echo -e "${RED}Failed to build Docker image${NC}"
    exit 1
fi
echo -e "${GREEN}✓ Docker image built successfully${NC}\n"

# Step 3: Push Docker Image
echo -e "${YELLOW}[3/7] Pushing Docker image to Docker Hub...${NC}"
docker push ${DOCKER_USER}/${IMAGE_NAME}:${IMAGE_TAG}
if [ $? -ne 0 ]; then
    echo -e "${RED}Failed to push Docker image. Make sure you're logged in with 'docker login'${NC}"
    exit 1
fi
echo -e "${GREEN}✓ Docker image pushed successfully${NC}\n"

# Step 4: Deploy Metrics Server (if not exists)
echo -e "${YELLOW}[4/7] Deploying metrics-server...${NC}"
if kubectl get deployment -n kube-system metrics-server &>/dev/null; then
    echo -e "${GREEN}✓ Metrics server already exists${NC}\n"
else
    kubectl apply -f deploy/components.yaml
    echo -e "${GREEN}✓ Metrics server deployed${NC}\n"
fi

# Step 5: Deploy Overcommit CRDs
echo -e "${YELLOW}[5/7] Deploying Overcommit CRDs...${NC}"
kubectl apply -f deploy/overcommit-classes.yaml
kubectl apply -f deploy/overcommit-config.yaml
echo -e "${GREEN}✓ Overcommit CRDs deployed${NC}\n"

# Step 6: Deploy Additional RBAC Permissions
echo -e "${YELLOW}[6/7] Setting up RBAC permissions...${NC}"
cat <<EOF | kubectl apply -f -
---
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRole
metadata:
  name: node-aware-scheduler-extra
rules:
- apiGroups: [""]
  resources: ["configmaps"]
  verbs: ["get", "list", "watch"]
- apiGroups: ["overcommit.inditex.dev"]
  resources: ["overcommitclasses"]
  verbs: ["get", "list", "watch"]
- apiGroups: [""]
  resources: ["nodes"]
  verbs: ["get", "list", "watch"]
- apiGroups: [""]
  resources: ["pods"]
  verbs: ["get", "list", "watch"]
---
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRoleBinding
metadata:
  name: node-aware-scheduler-extra
subjects:
- kind: ServiceAccount
  name: node-aware-scheduler
  namespace: kube-system
roleRef:
  kind: ClusterRole
  name: node-aware-scheduler-extra
  apiGroup: rbac.authorization.k8s.io
EOF
echo -e "${GREEN}✓ RBAC permissions configured${NC}\n"

# Step 7: Deploy Node-Aware Scheduler
echo -e "${YELLOW}[7/7] Deploying node-aware scheduler...${NC}"

# Clean up old deployment if exists
if kubectl get deployment -n ${NAMESPACE} node-aware-scheduler &>/dev/null; then
    echo "Cleaning up old deployment..."
    kubectl delete deployment -n ${NAMESPACE} node-aware-scheduler
    sleep 3
fi

# Deploy scheduler
kubectl apply -f deploy/scheduler-complete.yaml

# Wait for deployment to be ready
echo "Waiting for scheduler to be ready..."
kubectl wait --for=condition=available --timeout=120s     deployment/node-aware-scheduler -n ${NAMESPACE} 2>/dev/null || true

# Check status
if kubectl get pods -n ${NAMESPACE} -l component=node-aware-scheduler | grep -q "Running"; then
    echo -e "${GREEN}✓ Node-aware scheduler deployed and running${NC}\n"
else
    echo -e "${YELLOW}⚠ Scheduler deployed but not yet running. Check logs with:${NC}"
    echo -e "  kubectl logs -n ${NAMESPACE} -l component=node-aware-scheduler"
fi

# Display status
echo -e "${BLUE}========================================${NC}"
echo -e "${BLUE}Deployment Complete!${NC}"
echo -e "${BLUE}========================================${NC}\n"

echo -e "${GREEN}Scheduler Status:${NC}"
kubectl get pods -n ${NAMESPACE} -l component=node-aware-scheduler

echo -e "\n${GREEN}Available Overcommit Classes:${NC}"
kubectl get overcommitclasses 2>/dev/null || echo "  (No CRDs found)"

echo -e "\n${YELLOW}Next Steps:${NC}"
echo "1. Check scheduler logs:"
echo "   kubectl logs -n ${NAMESPACE} -l component=node-aware-scheduler -f"
echo ""
echo "2. Deploy a test pod:"
echo "   kubectl apply -f tests/comprehensive/test-performance-new.yaml"
echo ""
echo "3. Verify pod was scheduled by node-aware-scheduler:"
echo "   kubectl describe pod <pod-name> | grep 'node-aware-scheduler'"

echo -e "\n${GREEN}🎉 Node-Aware Scheduler is ready to use!${NC}"
