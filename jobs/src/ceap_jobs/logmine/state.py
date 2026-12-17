import base64
import zlib
from typing import Any

import jsonpickle
from drain3 import TemplateMiner
from drain3.memory_buffer_persistence import MemoryBufferPersistence
from drain3.template_miner_config import TemplateMinerConfig

DEPTH = 4
SIMILARITY = 0.4
MAX_CHILDREN = 100
OTHER = "other"
TEMPLATE_ATTENTION = 20_000


def build_config() -> TemplateMinerConfig:
    config = TemplateMinerConfig()
    config.drain_depth = DEPTH
    config.drain_sim_th = SIMILARITY
    config.drain_max_children = MAX_CHILDREN
    config.drain_max_clusters = None
    config.parametrize_numeric_tokens = False
    config.masking_instructions = []
    config.snapshot_compress_state = True
    config.snapshot_interval_minutes = 10**9
    config.profiling_enabled = False
    return config


def load_miner(state: bytes | None) -> Any:
    buffer = MemoryBufferPersistence()
    buffer.state = state
    miner = TemplateMiner(buffer, build_config())
    miner.persistence_handler = None
    return miner


def dump_state(miner: Any) -> bytes:
    raw = jsonpickle.dumps(miner.drain, keys=True).encode()
    return base64.b64encode(zlib.compress(raw))


def template_id(cluster: Any) -> str:
    return OTHER if cluster is None else f"t{cluster.cluster_id}"


def templates(miner: Any) -> dict[str, str]:
    return {f"t{c.cluster_id}": c.get_template() for c in miner.drain.clusters}
