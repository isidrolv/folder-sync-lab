"""Read-only analysis of a folder pair; never writes to selected folders."""

from __future__ import annotations

import os
from dataclasses import dataclass

from .control import RunControl
from .model import SyncMode, SyncPlan
from .paths import ValidatedPair, validate_pair
from .planner import plan
from .scanner import scan
from .volume import VolumeInfo, volume_info


@dataclass
class Preview:
    plan: SyncPlan
    left_volume: VolumeInfo
    right_volume: VolumeInfo

    def to_dict(self) -> dict[str, object]:
        return {
            "plan": self.plan.to_dict(),
            "left_volume": self.left_volume.to_dict(),
            "right_volume": self.right_volume.to_dict(),
        }


def analyze_pair(pair: ValidatedPair, control: RunControl | None = None) -> Preview:
    ctl = control if control is not None else RunControl()
    ctl.checkpoint()
    left_volume = volume_info(pair.left)
    right_volume = volume_info(pair.right)
    left_snapshot = scan(pair.left, ctl)
    right_snapshot = scan(pair.right, ctl)
    sync_plan = plan(left_snapshot, right_snapshot, None, SyncMode.ONE_WAY)
    return Preview(
        plan=sync_plan,
        left_volume=left_volume,
        right_volume=right_volume,
    )


def analyze_folders(
    left: str | os.PathLike[str],
    right: str | os.PathLike[str],
    control: RunControl | None = None,
) -> Preview:
    ctl = control if control is not None else RunControl()
    ctl.checkpoint()
    pair = validate_pair(left, right)
    return analyze_pair(pair, ctl)
