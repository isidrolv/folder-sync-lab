"""Previous-version retention under ``.folder-sync-lab/versions``."""

from __future__ import annotations

import os
import stat as stat_module
import time
from pathlib import Path

from .errors import ChangedError, InvalidRootError
from .fsmeta import (
    INTERNAL_DIR,
    OWNER_FILE,
    OWNER_MARKER,
    has_unsupported_attributes,
    open_readonly_no_reparse,
    read_owner_marker,
)
from .stream import BLOCK_SIZE, hash_regular_file
from .paths import verify_components


def restore_copy(root: Path, version: Path, output: Path) -> None:
    """Export a verified copy without replacing an existing file on Windows."""
    import tempfile
    import shutil

    internal = root / INTERNAL_DIR
    verify_components(version)
    verify_components(output.parent)
    if (not version.resolve().is_relative_to((internal / 'versions').resolve())
            or version.suffix.lower() != '.bak'
            or output.resolve().is_relative_to(internal.resolve())
            or (read_owner_marker(internal) or '').strip() != OWNER_MARKER):
        raise InvalidRootError('Selecciona una versión válida y una salida fuera del área interna')
    if os.path.lexists(output):
        raise FileExistsError('Elige un nombre de archivo que no exista')
    expected = hash_regular_file(version).sha256
    with tempfile.NamedTemporaryFile(dir=output.parent, delete=False) as temp:
        temporary = Path(temp.name)
    try:
        with os.fdopen(open_readonly_no_reparse(version), 'rb') as source, temporary.open('wb') as dest:
            shutil.copyfileobj(source, dest, BLOCK_SIZE)
            dest.flush()
            os.fsync(dest.fileno())
        if hash_regular_file(temporary).sha256 != expected:
            raise ChangedError('No se pudo verificar la copia restaurada')
        os.rename(temporary, output)
    finally:
        temporary.unlink(missing_ok=True)


class Versions:
    def __init__(self, root: Path) -> None:
        self._root = root

    @property
    def root(self) -> Path:
        return self._root

    @classmethod
    def open(cls, destination_root: str | os.PathLike[str]) -> "Versions":
        base = Path(destination_root)
        root = base / INTERNAL_DIR
        marker = root / OWNER_FILE
        if os.path.lexists(root):
            try:
                meta = os.lstat(root)
            except OSError as exc:
                raise InvalidRootError(f"Cannot inspect {INTERNAL_DIR}: {exc}") from exc
            if not stat_module.S_ISDIR(meta.st_mode) or has_unsupported_attributes(
                meta
            ):
                raise InvalidRootError(
                    f"{INTERNAL_DIR} is not a plain owned directory; move it aside before synchronizing"
                )
            if not os.path.lexists(marker):
                raise InvalidRootError(
                    f"{INTERNAL_DIR} exists without an ownership marker; move it aside before synchronizing"
                )
            content = read_owner_marker(root)
            if content is None:
                raise InvalidRootError(
                    f"{INTERNAL_DIR} ownership marker is unreadable; move it aside before synchronizing"
                )
            if content.strip() != OWNER_MARKER:
                raise InvalidRootError(
                    f"{INTERNAL_DIR} belongs to another application"
                )
        else:
            try:
                os.makedirs(root / "versions", exist_ok=False)
                with open(marker, "x", encoding="utf-8") as handle:
                    handle.write(OWNER_MARKER)
                    handle.flush()
                    os.fsync(handle.fileno())
            except OSError as exc:
                raise InvalidRootError(
                    f"Cannot create {INTERNAL_DIR}: {exc}"
                ) from exc
        versions_dir = root / "versions"
        try:
            if os.path.lexists(versions_dir):
                meta = os.lstat(versions_dir)
                if not stat_module.S_ISDIR(
                    meta.st_mode
                ) or has_unsupported_attributes(meta):
                    raise InvalidRootError(
                        f"{INTERNAL_DIR}/versions is not a plain directory"
                    )
            else:
                os.mkdir(versions_dir)
        except OSError as exc:
            raise InvalidRootError(
                f"Cannot prepare {INTERNAL_DIR}/versions: {exc}"
            ) from exc
        return cls(root)

    def retain(self, relative_path: str, existing: str | os.PathLike[str]) -> Path:
        """Copy the current destination file into the versions area."""
        folder = self._root / "versions" / Path(*relative_path.split("/"))
        parent = folder.parent
        try:
            parent.mkdir(parents=True, exist_ok=True)
        except OSError as exc:
            raise ChangedError(f"Cannot prepare version folder: {exc}") from exc
        try:
            source_meta = os.lstat(existing)
        except OSError as exc:
            raise ChangedError(
                f"Cannot retain destination version: {exc}"
            ) from exc
        if not stat_module.S_ISREG(
            source_meta.st_mode
        ) or has_unsupported_attributes(source_meta):
            raise ChangedError("Destination is not a plain regular file")
        stamp = time.time_ns()
        name = folder.name
        counter = 0
        while True:
            suffix = (
                f"{name}.{stamp}.bak"
                if counter == 0
                else f"{name}.{stamp}.{counter}.bak"
            )
            target = parent / suffix
            descriptor = open_readonly_no_reparse(existing)
            try:
                with os.fdopen(descriptor, "rb", closefd=True) as source:
                    descriptor = -1
                    created = False
                    try:
                        with open(target, "xb") as destination:
                            created = True
                            while True:
                                chunk = source.read(BLOCK_SIZE)
                                if not chunk:
                                    break
                                destination.write(chunk)
                            destination.flush()
                            os.fsync(destination.fileno())
                    except FileExistsError:
                        counter += 1
                        if counter > 10_000:
                            raise ChangedError(
                                "Cannot allocate a unique version name"
                            )
                        continue
                    except OSError as exc:
                        if created:
                            try:
                                os.remove(target)
                            except OSError:
                                pass
                        raise ChangedError(
                            f"Cannot retain previous version: {exc}"
                        ) from exc
                    return target
            finally:
                if descriptor != -1:
                    os.close(descriptor)

    def used_bytes(self) -> int:
        total = 0

        def walk(directory: Path) -> None:
            nonlocal total
            if not os.path.lexists(directory):
                return
            try:
                meta = os.lstat(directory)
            except OSError:
                return
            if not stat_module.S_ISDIR(
                meta.st_mode
            ) or has_unsupported_attributes(meta):
                return
            try:
                with os.scandir(directory) as iterator:
                    for item in iterator:
                        path = Path(item.path)
                        try:
                            child = os.lstat(path)
                        except OSError:
                            continue
                        if has_unsupported_attributes(child):
                            continue
                        if stat_module.S_ISDIR(child.st_mode):
                            walk(path)
                        elif stat_module.S_ISREG(child.st_mode):
                            total += child.st_size
            except OSError:
                return

        walk(self._root / "versions")
        return total
