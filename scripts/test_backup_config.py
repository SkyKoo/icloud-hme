import json
from pathlib import Path
import runpy
import unittest

MODULE = runpy.run_path(str(Path(__file__).with_name('backup-config.py')))
VALIDATE = MODULE['validate_snapshot']
DATA = MODULE['DATA']


class AccountBackupTests(unittest.TestCase):
    def files(self, document):
        return {DATA + 'accounts.json': (json.dumps(document).encode(), {})}

    def test_credentials_and_external_mailbox_are_preserved_without_filtering(self):
        document = {'accounts': {'fixture': {'id': 'fixture', 'cookies': {'fixture': 'value'},
                    'app_password': 'fixture-only', 'mailbox': {'password': 'fixture-mail'}}}}
        files = self.files(document)
        VALIDATE(files, {})
        self.assertEqual(json.loads(files[DATA + 'accounts.json'][0]), document)

    def test_truncated_or_wrong_account_shapes_are_rejected(self):
        for document in ({}, {'accounts': []}, {'accounts': {'x': {'id': 'different'}}},
                         {'accounts': {'x': {'id': 'x', 'cookies': []}}},
                         {'accounts': {'x': {'id': 'x', 'app_password': 123}}}):
            with self.subTest(document=document), self.assertRaises(RuntimeError):
                VALIDATE(self.files(document), {})
        with self.assertRaises(RuntimeError):
            VALIDATE({DATA + 'accounts.json': (b'{"accounts":', {})}, {})

    def test_new_data_files_require_explicit_backup_scope_review(self):
        files = self.files({'accounts': {}})
        files[DATA + 'unexpected.db'] = (b'fixture', {})
        with self.assertRaisesRegex(RuntimeError, 'review'):
            VALIDATE(files, {})


if __name__ == '__main__':
    unittest.main()
