FROM python:3.12-slim AS build
WORKDIR /app
COPY services/infer-service/pyproject.toml ./
COPY services/infer-service/src ./src
RUN pip install --no-cache-dir .

FROM python:3.12-slim
RUN useradd --create-home --uid 10001 app
WORKDIR /app
COPY --from=build /usr/local/lib/python3.12/site-packages /usr/local/lib/python3.12/site-packages
COPY --from=build /usr/local/bin /usr/local/bin
COPY services/infer-service/deploy/models.json /app/deploy/models.json
COPY services/infer-service/deploy/grpc_healthcheck.py /app/deploy/grpc_healthcheck.py
USER app
EXPOSE 50051
ENV GRPC_ADDRESS=0.0.0.0:50051 MODEL_MANIFEST=/app/deploy/models.json
ENTRYPOINT ["python", "-m", "infer_service"]
