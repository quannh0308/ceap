import hashlib
import hmac

from ceap_jobs.personal.normalise import normalise


def hash_value(key: bytes, kind: str, value: str) -> str:
    return hmac.new(key, normalise(kind, value).encode(), hashlib.sha256).hexdigest()
