import os

import grpc
from grpc_health.v1 import health_pb2, health_pb2_grpc


def main() -> None:
    address = os.getenv("HEALTHCHECK_GRPC_ADDRESS", "127.0.0.1:50051")
    channel = grpc.insecure_channel(address)
    try:
        response = health_pb2_grpc.HealthStub(channel).Check(
            health_pb2.HealthCheckRequest(service="inference.v1.InferenceService"), timeout=3
        )
        if response.status != health_pb2.HealthCheckResponse.SERVING:
            raise SystemExit(1)
    finally:
        channel.close()


if __name__ == "__main__":
    main()
