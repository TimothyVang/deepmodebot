import contextlib
import hashlib
import io
import tarfile
import unittest

from evals.impact import skills


def snapshot(files, body=''):
    stream = io.BytesIO()
    with tarfile.open(fileobj=stream, mode='w') as archive:
        for path, text in files.items():
            data = text.encode('utf-8')
            member = tarfile.TarInfo(path)
            member.size = len(data)
            archive.addfile(member, io.BytesIO(data))
    return {'ref': 'pinned', 'archive': stream.getvalue(), 'body': body,
            'skills': sorted(path.split('/')[0] for path in files if path.endswith('/SKILL.md'))}


def content(archive, path):
    with tarfile.open(fileobj=io.BytesIO(archive)) as tar:
        return tar.extractfile(path).read().decode('utf-8')


class SkillOptimization(unittest.TestCase):
    def test_transitive_references_and_command_block_retirement(self):
        snap = snapshot({'alpha/SKILL.md': 'See skill://beta.', 'beta/SKILL.md': 'See ../gamma/SKILL.md',
                         'gamma/SKILL.md': 'Gamma', 'free/SKILL.md': 'Free'}, 'Read skill://alpha')
        self.assertEqual(skills.dependencies(snap)['beta'], ['gamma'])
        with self.assertRaisesRegex(ValueError, 'alpha -> beta -> gamma'):
            skills.validate_retirement(snap, 'gamma')
        with self.assertRaisesRegex(ValueError, '<command> -> alpha'):
            skills.validate_retirement(snap, 'alpha')
        skills.validate_retirement(snap, 'free')
        with self.assertRaisesRegex(ValueError, 'unknown skill'):
            skills.validate_retirement(snap, 'missing')

    def test_references_in_nested_files_and_explicit_paths(self):
        snap = snapshot({'a/SKILL.md': 'A', 'a/references/details.md': 'Use skill://b/guide',
                         'b/SKILL.md': 'B', 'c/SKILL.md': 'See .omp/skills/a/SKILL.md'})
        with self.assertRaisesRegex(ValueError, 'a -> b'):
            skills.validate_retirement(snap, 'b')
        with self.assertRaisesRegex(ValueError, 'c -> a'):
            skills.validate_retirement(snap, 'a')

    def test_compression_is_reproducible_reversible_and_conservative(self):
        original = ('---\nname: alpha\n---\n\nExplain the evidence.\n\nExplain the evidence.\n\n'
                    'Never remove this guard.\n\nNever remove this guard.\n\n'
                    '```\nrepeat\n\nrepeat\n```\n\n[link](skill://beta)\n\n[link](skill://beta)\n')
        snap = snapshot({'alpha/SKILL.md': original, 'alpha/ref.md': 'unchanged', 'beta/SKILL.md': 'beta'})
        first, second = skills.compress(snap, 'alpha'), skills.compress(snap, 'alpha')
        self.assertEqual(first['archive'], second['archive'])
        self.assertEqual(first['compression'], second['compression'])
        evidence = first['compression']
        self.assertEqual(evidence['source_archive_sha256'], hashlib.sha256(snap['archive']).hexdigest())
        self.assertEqual(evidence['archive_sha256'], hashlib.sha256(first['archive']).hexdigest())
        compressed = content(first['archive'], 'alpha/SKILL.md')
        self.assertEqual(compressed.count('Explain the evidence.'), 1)
        self.assertEqual(compressed.count('Never remove this guard.'), 2)
        self.assertEqual(compressed.count('repeat'), 2)
        self.assertEqual(compressed.count('[link]'), 2)
        lines = compressed.splitlines(keepends=True)
        for removal in evidence['files'][0]['removed']:
            lines.insert(removal['line'] - 1, removal['text'])
        self.assertEqual(''.join(lines), original)
        self.assertEqual(content(first['archive'], 'alpha/ref.md'), 'unchanged')
        self.assertEqual(skills.dependencies(first), skills.dependencies(snap))
        self.assertGreater(evidence['bytes_saved'], 0)

    def test_reference_tables_are_reversible_and_fenced_examples_untouched(self):
        reference = ('| Heading | Value |\n| --- | --- |\n| Before | After |\n\n'
                     '```\n| Example | Value |\n```\n\n| Never | change |\n')
        snap = snapshot({'alpha/SKILL.md': 'Alpha', 'alpha/references/table.md': reference,
                         'alpha/assets/example.md': '| Before | After |\n'})
        variant = skills.compress(snap, 'alpha')
        path = 'alpha/references/table.md'
        compressed = content(variant['archive'], path)
        self.assertIn('| Heading|Value |', compressed)
        self.assertIn('| Example | Value |', compressed)
        self.assertIn('| Never | change |', compressed)
        self.assertEqual(content(variant['archive'], 'alpha/assets/example.md'), '| Before | After |\n')
        lines = compressed.splitlines(keepends=True)
        for change in variant['compression']['files'][0]['replacements']:
            self.assertEqual(lines[change['line'] - 1], change['after'])
            lines[change['line'] - 1] = change['before']
        self.assertEqual(''.join(lines), reference)

    def test_core_retirement_and_abbreviated_flags_rejected(self):
        snap = snapshot({'deepmodebot/SKILL.md': 'Core'})
        with self.assertRaisesRegex(ValueError, 'cannot be retired'):
            skills.validate_retirement(snap, 'deepmodebot')
        stderr = io.StringIO()
        with contextlib.redirect_stderr(stderr), self.assertRaises(SystemExit) as error:
            skills.main(['preview', '--ref', 'HEAD', '--ski', 'deepmodebot'])
        self.assertEqual(error.exception.code, 2)
        self.assertIn('unrecognized arguments: --ski deepmodebot', stderr.getvalue())

    def test_bad_inventory_and_unknown_compression_are_rejected(self):
        snap = snapshot({'alpha/SKILL.md': 'alpha'})
        with self.assertRaises(ValueError):
            skills.compress(snap, 'missing')
        with self.assertRaises(ValueError):
            skills.dependencies({**snap, 'skills': []})


if __name__ == '__main__':
    unittest.main()
