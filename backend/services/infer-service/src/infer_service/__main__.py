from __future__ import annotations

import logging
import os
import signal
import threading

from infer_service.config import Settings
from infer_service.server import create_server


def main() -> None:
    logging.basicConfig(
        level=os.getenv("LOG_LEVEL", "INFO"),
        format='{"timestamp":"%(asctime)s","level":"%(levelname)s","logger":"%(name)s","message":"%(message)s"}',
    )
    settings = Settings.from_env()
    server = create_server(settings)
    stopped = threading.Event()

    def stop(signum, frame) -> None:
        del signum, frame
        if not stopped.is_set():
            stopped.set()
            server.stop(grace=10)

    signal.signal(signal.SIGTERM, stop)
    signal.signal(signal.SIGINT, stop)
    server.start()
    server.wait_for_termination()


if __name__ == "__main__":
    main()
