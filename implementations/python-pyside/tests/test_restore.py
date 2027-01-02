import pytest
from folder_sync.core.backup import Versions, restore_copy


def test_restore_never_overwrites(tmp_path):
    root = tmp_path / 'right'
    root.mkdir()
    current = root / 'file'
    current.write_bytes(b'old')
    version = Versions.open(root).retain('file', current)
    current.write_bytes(b'new')
    with pytest.raises(FileExistsError):
        restore_copy(root, version, current)
    output = tmp_path / 'restored'
    restore_copy(root, version, output)
    assert output.read_bytes() == version.read_bytes() == b'old'
    assert current.read_bytes() == b'new'
