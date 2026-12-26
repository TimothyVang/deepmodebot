"""Inspect dependencies and construct conservative variants of pinned skill archives."""
import argparse
import copy
import hashlib
import io
import json
import posixpath
import re
import sys
import tarfile
from pathlib import Path


_URI = re.compile(r'(?<![\w-])skill://([a-zA-Z0-9](?:[\w.-]*[\w-])?)')
_PATH = re.compile(r'(?<![\w.-])((?:\.\.?/|[\w.-]+/)+[\w.-]+(?:/SKILL\.md)?)(?![\w.-])')
_GUARD = re.compile(r'\b(?:must|never|always|shall|required|forbidden|do not|ensure|only|unless|avoid|prevent)\b', re.I)


def _archive(snapshot):
    if not isinstance(snapshot, dict) or not isinstance(snapshot.get('archive'), bytes):
        raise ValueError('snapshot must contain archive bytes')
    try:
        with tarfile.open(fileobj=io.BytesIO(snapshot['archive']), mode='r:*') as archive:
            entries = []
            seen = set()
            for member in archive:
                name = member.name.rstrip('/')
                parts = name.split('/')
                if not name or name.startswith('/') or any(p in ('', '.', '..') for p in parts) or name in seen:
                    raise ValueError('unsafe or duplicate archive member: ' + member.name)
                if not (member.isfile() or member.isdir()):
                    raise ValueError('unsupported archive member: ' + member.name)
                seen.add(name)
                entries.append((member, archive.extractfile(member).read() if member.isfile() else None))
    except (tarfile.TarError, OSError) as exc:
        raise ValueError('invalid skill archive') from exc
    names = sorted(m.name.split('/')[0] for m, data in entries
                   if data is not None and re.fullmatch(r'[^/]+/SKILL\.md', m.name))
    if not isinstance(snapshot.get('skills'), list) or sorted(snapshot['skills']) != names:
        raise ValueError('snapshot skill inventory does not match archive')
    if not isinstance(snapshot.get('body'), str):
        raise ValueError('snapshot command body is missing')
    return entries, names


def _references(text, source, names):
    found = set(_URI.findall(text)) & names
    for match in _PATH.finditer(text):
        path = match.group(1)
        parts = path.split('/')
        for i, part in enumerate(parts):
            if part in names and i + 1 < len(parts) and (parts[i + 1] == 'SKILL.md' or
                    (i and parts[i - 1] == 'skills')):
                found.add(part)
        if source:
            resolved = posixpath.normpath(posixpath.join(posixpath.dirname(source), path))
            root = resolved.split('/')[0]
            if root in names and resolved != '..' and not resolved.startswith('../'):
                found.add(root)
    return found


def dependencies(snapshot):
    entries, names = _archive(snapshot)
    known = set(names)
    graph = {name: set() for name in names}
    graph['<command>'] = _references(snapshot['body'], '', known)
    for member, data in entries:
        if data is None or member.name.split('/')[0] not in known:
            continue
        try:
            text = data.decode('utf-8')
        except UnicodeDecodeError:
            continue
        owner = member.name.split('/')[0]
        graph[owner].update(_references(text, member.name, known) - {owner})
    return {name: sorted(targets) for name, targets in graph.items()}


def validate_retirement(snapshot, name):
    graph = dependencies(snapshot)
    if not isinstance(name, str) or name not in graph or name == '<command>':
        raise ValueError('unknown skill: ' + str(name))
    if name == 'deepmodebot':
        raise ValueError('deepmodebot is required and cannot be retired')
    for source in sorted(graph):
        if source == name:
            continue
        queue = [(source, [source])]
        seen = {source}
        while queue:
            node, path = queue.pop(0)
            for target in graph[node]:
                if target == name:
                    raise ValueError('skill is required: ' + ' -> '.join(path + [target]))
                if target not in seen:
                    seen.add(target)
                    queue.append((target, path + [target]))


def _compress_text(data):
    try:
        text = data.decode('utf-8')
    except UnicodeDecodeError:
        return data, [], []
    lines = text.splitlines(keepends=True)
    result, removed, replacements = [], [], []
    frontmatter = bool(lines and lines[0].rstrip('\r\n') == '---')
    fenced = None
    previous = None
    for index, line in enumerate(lines):
        stripped = line.rstrip('\r\n')
        if frontmatter:
            result.append(line)
            if index and stripped == '---':
                frontmatter = False
            continue
        fence = re.match(r'^ {0,3}(`{3,}|~{3,})', stripped)
        if fence:
            marker = fence.group(1)
            if fenced is None:
                fenced = marker
            elif marker[0] == fenced[0] and len(marker) >= len(fenced):
                fenced = None
            previous = None
        if (fenced is None and fence is None and stripped.startswith('|') and stripped.endswith('|')
                and ' | ' in stripped and not re.search(r'[`\[\]<>\\]', stripped)
                and not _GUARD.search(stripped)):
            compacted = line.replace(' | ', '|')
            replacements.append({'line': index + 1, 'before': line, 'after': compacted})
            line = compacted
            stripped = line.rstrip('\r\n')
        safe = (fenced is None and fence is None and stripped and not stripped[0].isspace()
                and (index == 0 or not lines[index - 1].strip())
                and not re.search(r'[`\[\]<>|#*_=!\\]', stripped)
                and not re.search(r'(?:https?://|skill://|\S+@\S+)', stripped)
                and not re.match(r'[-+>]|\d+[.)]\s', stripped)
                and not _GUARD.search(stripped))
        # Only exact, immediately repeated standalone paragraphs are removable.
        standalone = (index + 1 == len(lines) or not lines[index + 1].strip())
        if safe and standalone and previous == line:
            removed.append({'line': index + 1, 'text': line})
            continue
        result.append(line)
        if stripped:
            previous = line if safe and standalone else None
    return ''.join(result).encode('utf-8'), removed, replacements


def compress(snapshot, name):
    entries, names = _archive(snapshot)
    if name not in names:
        raise ValueError('unknown skill: ' + str(name))
    output = io.BytesIO()
    changes = []
    with tarfile.open(fileobj=output, mode='w', format=tarfile.PAX_FORMAT) as archive:
        for member, data in entries:
            item = copy.copy(member)
            if (data is not None and (member.name == name + '/SKILL.md'
                    or (member.name.startswith(name + '/references/') and member.name.endswith('.md')))):
                replacement, removed, replacements = _compress_text(data)
                if removed or replacements:
                    changes.append({'path': member.name, 'before_sha256': hashlib.sha256(data).hexdigest(),
                                    'after_sha256': hashlib.sha256(replacement).hexdigest(),
                                    'before_bytes': len(data), 'after_bytes': len(replacement), 'removed': removed,
                                    'replacements': replacements})
                data = replacement
                item.size = len(data)
            archive.addfile(item, io.BytesIO(data) if data is not None else None)
    variant = dict(snapshot)
    variant['archive'] = output.getvalue()
    variant['compression'] = {'skill': name, 'source_archive_sha256': hashlib.sha256(snapshot['archive']).hexdigest(),
                              'archive_sha256': hashlib.sha256(variant['archive']).hexdigest(), 'files': changes,
                              'bytes_saved': sum(c['before_bytes'] - c['after_bytes'] for c in changes)}
    return variant


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__, allow_abbrev=False)
    parser.add_argument('action', choices=('inspect', 'preview'))
    parser.add_argument('--ref', required=True, help='pinned git revision')
    parser.add_argument('--skill', help='skill to preview or check for retirement')
    args = parser.parse_args(argv)
    if args.action == 'preview' and not args.skill:
        parser.error('preview requires --skill')
    sys.path.insert(0, str(Path(__file__).resolve().parents[2]))
    from evals.impact.run import skill_snapshot
    snapshot = skill_snapshot(args.ref)
    if args.action == 'preview':
        result = compress(snapshot, args.skill)['compression']
    else:
        result = {'ref': snapshot['ref'], 'dependencies': dependencies(snapshot)}
        if args.skill:
            try:
                validate_retirement(snapshot, args.skill)
                result['retirement'] = {'allowed': True}
            except ValueError as exc:
                result['retirement'] = {'allowed': False, 'reason': str(exc)}
    print(json.dumps(result, indent=2, ensure_ascii=False))
    return 0


if __name__ == '__main__':
    raise SystemExit(main())
