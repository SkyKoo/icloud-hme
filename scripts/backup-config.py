#!/usr/bin/env python3
"""Project-owned account/configuration backup for the O machine's 1Panel task."""
import json
import sys

sys.path.insert(0, '/opt/ogg-backup')
import cloud_config_backup as backup

DATA = 'opt/icloud-hme/data/'


def validate_snapshot(files, directories):
    """Reject incomplete account JSON and unreviewed new persistent data files."""
    if {name for name in files if name.startswith(DATA)} != {DATA + 'accounts.json'}:
        raise RuntimeError('HME persistent data changed; review the project backup scope.')
    try:
        document = json.loads(files[DATA + 'accounts.json'][0])
        accounts = document['accounts']
        if not isinstance(accounts, dict):
            raise ValueError()
        for identifier, account in accounts.items():
            if not isinstance(account, dict) or account.get('id') != identifier:
                raise ValueError()
            cookies = account.get('cookies')
            if cookies is not None and (not isinstance(cookies, dict) or
                                       not all(isinstance(value, str) for value in cookies.values())):
                raise ValueError()
            if not isinstance(account.get('app_password', ''), str):
                raise ValueError()
            mailbox = account.get('mailbox')
            if mailbox is not None and not isinstance(mailbox, dict):
                raise ValueError()
    except (ValueError, TypeError, KeyError, UnicodeError):
        raise RuntimeError('HME account snapshot is not valid; no upload was started.') from None


SPEC = {
    'name': 'O-HME-Config-GoogleDrive',
    'helper': 'O-HME-Config-Upload-GoogleDrive',
    'state': '/opt/1panel/backup/ogg-hme-config',
    'stage': 'hme-config',
    'locks': ('/opt/icloud-hme/.deploy.lock',),
    'items': (
        '/opt/icloud-hme/.env', '/opt/icloud-hme/compose.yaml',
        '/opt/icloud-hme/current.json', '/opt/icloud-hme/data',
        '/opt/icloud-hme/tools/backup-config.py',
    ),
    'validate': validate_snapshot,
}

if __name__ == '__main__':
    backup.main(SPEC)
