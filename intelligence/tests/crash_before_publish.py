"""Fault injection only for the disposable verify_evaluation_chain stack."""
import asyncio
import os
from pathlib import Path
from unittest.mock import patch

from poligon_intelligence.evaluation_worker import EvaluationWorker, run_worker


async def crash(self, job, guard, msg):
    if self.state.data["terminal"]["kind"] != "completed":
        raise RuntimeError("Expected a saved assessment")
    # Leave a margin between broker redelivery and Platform lease expiry.
    await asyncio.sleep(5)
    await guard.pulse()
    print("Saved result, exiting without publishing or acknowledging", flush=True)
    os._exit(73)


if __name__ == "__main__":
    root = Path(__file__).resolve().parents[1] / "output/evaluation-chain"
    if Path(os.environ["INTELLIGENCE_WORKER_DB"]).resolve().parent.parent != root:
        raise RuntimeError("Disposable stack required")
    with patch.object(EvaluationWorker, "publish_terminal", crash):
        asyncio.run(run_worker())
