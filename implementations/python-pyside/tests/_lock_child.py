from __future__ import annotations

import os
import sys


def main() -> int:
    from folder_sync.core.errors import LockBusyError
    from folder_sync.core.lock import LOCK_NAME, acquire_lab_lock

    mode = sys.argv[1]
    name = sys.argv[2] if len(sys.argv) > 2 else LOCK_NAME
    if mode == "blocked":
        try:
            acquire_lab_lock(name=name)
        except LockBusyError:
            return 0
        return 1
    if mode == "acquire":
        guard = acquire_lab_lock(name=name)
        guard.release()
        return 0
    if mode == "abandon":
        guard = acquire_lab_lock(name=name)
        os._exit(0)
    return 2


if __name__ == "__main__":
    raise SystemExit(main())
