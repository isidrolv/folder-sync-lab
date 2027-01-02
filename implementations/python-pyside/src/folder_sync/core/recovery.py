"""Reconcile a verified publication while the caller holds the lab mutex."""

from .control import RunControl
from .errors import ChangedError
from .journal import JournalStage
from .paths import validate_pair, verify_components
from .planner import valid_temporary_for
from .store import Profile, Store, VerifiedEntry
from .stream import hash_regular_file


def recover_published(store: Store, profile: Profile, control: RunControl) -> None:
    pending = store.pending_intents(profile.id)
    if not pending:
        return
    if len(pending) != 1 or store.load_profile(profile.id) != profile:
        raise ChangedError('Ambiguous recovery state; manual review required')
    intent = pending[0]
    relative = intent.relative_path
    if intent.stage != JournalStage.PUBLISHED or not valid_temporary_for(
        relative, intent.temporary_path
    ):
        raise ChangedError(f'Manual recovery required: {relative} ({intent.stage.name})')
    pair = validate_pair(profile.left_path, profile.right_path)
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
