import sqlite3

from folder_sync import cli
from folder_sync.core.errors import CancelledError


def test_cancel_during_analysis(monkeypatch):
    def cancel(args):
        raise CancelledError('cancelled')

    monkeypatch.setattr(cli, 'cmd_sync', cancel)
    assert cli.main(['sync', 'a', 'b']) == 130


def test_database_open_failure(monkeypatch, capsys):
    def fail(args):
        raise sqlite3.DatabaseError('invalid database')

    monkeypatch.setattr(cli, 'cmd_sync', fail)
    assert cli.main(['sync', 'a', 'b']) == 1
    assert 'invalid database' in capsys.readouterr().err
