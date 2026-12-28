.PHONY: test build-backend build-frontend tidy

tidy:
        cd backend && go mod tidy

test:
        cd backend && go test ./...

build-backend:
        cd backend && go build -o bin/workflow-admin ./services/workflow-admin/cmd
        cd backend && go build -o bin/workflow-runtime ./services/workflow-runtime/cmd

build-frontend:
        cd frontend && npm install && npm run build
