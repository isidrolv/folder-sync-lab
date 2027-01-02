"""Reconcile a verified publication while the caller holds the lab mutex."""

import os
import stat

from .backup import Versions
from .control import RunControl
from .errors import ChangedError
from .journal import JournalStage
from .paths import validate_pair, verify_components
from .planner import valid_temporary_for
from .store import Profile, Store, VerifiedEntry
from .stream import hash_regular_file


def recover_published(store: Store, profile: Profile, control: RunControl) -> bool:
    """Return True when moving a temporary invalidated the folder preview."""
    pending = store.pending_intents(profile.id)
    if not pending:
        return False
    if len(pending) != 1 or store.load_profile(profile.id) != profile:
        raise ChangedError('Ambiguous recovery state; manual review required')
    intent = pending[0]
    relative = intent.relative_path
    if not valid_temporary_for(relative, intent.temporary_path) or (
        relative.lower() == intent.temporary_path.lower()
    ):
        raise ChangedError(f'Manual recovery required: {relative} ({intent.stage.name})')
    pair = validate_pair(profile.left_path, profile.right_path)
    pair.left.verify_identity(profile.left_volume)
    pair.right.verify_identity(profile.right_volume)
    if intent.stage in (JournalStage.INTENT, JournalStage.TEMPORARY_VERIFIED):
        temp = pair.right.path.joinpath(*intent.temporary_path.split('/'))
        verify_components(temp.parent)
        control.checkpoint()
        try:
            meta = os.lstat(temp)
        except FileNotFoundError:
            if intent.stage == JournalStage.INTENT:
                store.abort_intent(intent.operation_id)
                return False
            # A crash between rename and journal update requires manual review.
            raise ChangedError(f'Missing verified temporary; check destination: {relative}')
        verify_components(temp)
        if not stat.S_ISREG(meta.st_mode) or meta.st_nlink != 1:
            raise ChangedError(f'Unsafe temporary: {relative}')
        if intent.stage == JournalStage.TEMPORARY_VERIFIED:
            if hash_regular_file(temp, control).sha256 != intent.expected_sha256:
                raise ChangedError(f'Temporary content changed: {relative}')
        quarantine = Versions.open(pair.right.path).root / 'recovery'
        quarantine.mkdir(exist_ok=True)
        verify_components(quarantine)
        control.checkpoint()
        os.rename(temp, quarantine / temp.name)
        store.abort_intent(intent.operation_id)
        return True
    for root, identity in ((pair.left, profile.left_volume), (pair.right, profile.right_volume)):
        root.verify_identity(identity)
        path = root.path.joinpath(*relative.split('/'))
        verify_components(path)
        if hash_regular_file(path, control).sha256 != intent.expected_sha256:
            raise ChangedError(f'Content changed; manual recovery required: {relative}')
    pair.left.verify_identity(profile.left_volume)
    pair.right.verify_identity(profile.right_volume)
    control.checkpoint()
    store.finalize_intent(
        intent.operation_id,
        VerifiedEntry.matching(relative, intent.expected_sha256, intent.expected_sha256),
    )
    return False
