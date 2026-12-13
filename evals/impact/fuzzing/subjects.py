"""Operator-owned disposable subjects with pinned identity and bounded native operations."""
import hashlib
import json
from pathlib import Path
import re

ROOT = Path(__file__).resolve().parents[3]
PROPERTIES = {'browser': {'text', 'value', 'count', 'checked', 'enabled'},
              'desktop': {'text', 'value', 'count', 'checked', 'enabled'}}
ACTIONS = {'browser': {'click', 'fill', 'check', 'uncheck', 'select'},
           'desktop': {'invoke', 'fill', 'select'}}


def entry_bytes(subject):
    path = Path(subject['entry']).resolve()
    scratch = (ROOT / '.scratch').resolve()
    if not path.is_relative_to(scratch) or not path.is_file():
        raise ValueError('subject entry must be a regular file inside repository .scratch')
    if path.stat().st_size > 1024 * 1024:
        raise ValueError('subject entry exceeds 1 MiB')
    content = path.read_bytes()
    if hashlib.sha256(content).hexdigest() != subject['sha256']:
        raise ValueError('subject entry identity changed; SHA-256 does not match')
    return content


def _validate_predicates(assertion):
    if not set(assertion) & {'equals', 'min', 'max', 'one_of'}:
        raise ValueError('assertion requires an observable predicate')
    for bound in ('min', 'max'):
        if bound in assertion and (type(assertion[bound]) not in (int, float) or
                                   not float('-inf') < assertion[bound] < float('inf')):
            raise ValueError('assertion bounds must be finite numbers')
    if 'one_of' in assertion and (not isinstance(assertion['one_of'], list) or not assertion['one_of']):
        raise ValueError('one_of must be a nonempty list')


def _validate_assertion(assertion, target):
    if not isinstance(assertion, dict) or not {'locator', 'property'} <= assertion.keys():
        raise ValueError('assertion requires locator and property')
    if set(assertion) - {'locator', 'property', 'equals', 'min', 'max', 'one_of'}:
        raise ValueError('unknown assertion fields')
    if not isinstance(assertion['locator'], str) or not 0 < len(assertion['locator']) <= 512:
        raise ValueError('invalid assertion locator')
    if not isinstance(assertion['property'], str) or assertion['property'] not in PROPERTIES[target]:
        raise ValueError('unsupported observable property')
    _validate_predicates(assertion)


def validate_assertions(assertions, target):
    if not isinstance(assertions, list) or len(assertions) > 100:
        raise ValueError('assertions must be a list of at most 100 predicates')
    for assertion in assertions:
        _validate_assertion(assertion, target)


def _validate_identity(subject):
    if not isinstance(subject['id'], str) or not re.fullmatch('[a-z][a-z0-9-]{0,79}', subject['id']):
        raise ValueError('subject id must be a lowercase slug')
    if not isinstance(subject['target'], str) or subject['target'] not in ACTIONS:
        raise ValueError('subject target must be browser or desktop')
    if not isinstance(subject['entry'], str) or not Path(subject['entry']).is_absolute():
        raise ValueError('subject entry must be an absolute disposable path')
    if not isinstance(subject['sha256'], str) or not re.fullmatch('[0-9a-f]{64}', subject['sha256']):
        raise ValueError('subject requires a pinned SHA-256 digest')
    entry_bytes(subject)


def _validate_operation_values(op, target):
    if op['action'] not in ('fill', 'select'):
        if 'values' in op:
            raise ValueError('this operation does not accept values')
        return
    if not isinstance(op.get('values'), list) or not 1 <= len(op['values']) <= 100:
        raise ValueError('fill/select require a bounded values list')
    if any(not isinstance(value, str) or len(value) > 256 or '\x00' in value for value in op['values']):
        raise ValueError('operation values must be strings of at most 256 characters')
    if target == 'desktop' and op['action'] == 'select' and any(not value.isdecimal() for value in op['values']):
        raise ValueError('desktop selections must be nonnegative list indices')


def _validate_operation(op, target):
    if not isinstance(op, dict) or not {'name', 'action', 'locator'} <= op.keys():
        raise ValueError('operation requires name, action and locator')
    if set(op) - {'name', 'action', 'locator', 'values', 'after'}:
        raise ValueError('unknown operation fields')
    if not isinstance(op['name'], str) or not re.fullmatch('[a-z][a-z0-9-]{0,79}', op['name']):
        raise ValueError('operation names must be unique lowercase slugs')
    if not isinstance(op['action'], str) or op['action'] not in ACTIONS[target]:
        raise ValueError('operation is not an allowed application-native action')
    if not isinstance(op['locator'], str) or not 0 < len(op['locator']) <= 512:
        raise ValueError('invalid operation locator')
    _validate_operation_values(op, target)
    validate_assertions(op.get('after', []), target)


def _validate_operations(operations, target):
    if not isinstance(operations, list) or not 1 <= len(operations) <= 100:
        raise ValueError('subject requires 1..100 named operations')
    names = set()
    for op in operations:
        _validate_operation(op, target)
        if op['name'] in names:
            raise ValueError('operation names must be unique lowercase slugs')
        names.add(op['name'])


def validate(subject):
    fields = {'schema', 'id', 'target', 'entry', 'sha256', 'operations', 'invariants'}
    if not isinstance(subject, dict) or set(subject) != fields or type(subject['schema']) is not int or subject['schema'] != 1:
        raise ValueError('expected schema-1 subject identity, operations and invariants')
    _validate_identity(subject)
    validate_assertions(subject['invariants'], subject['target'])
    if not subject['invariants']:
        raise ValueError('subject requires at least one always-observed invariant')
    _validate_operations(subject['operations'], subject['target'])
    return subject


def identity(subject):
    return {'id': subject['id'], 'entry_sha256': subject['sha256'],
            'contract_sha256': hashlib.sha256(json.dumps(subject, sort_keys=True, ensure_ascii=False,
                                                        allow_nan=False).encode()).hexdigest()}


def assert_values(assertions, values):
    for assertion, value in zip(assertions, values, strict=True):
        valid = True
        if 'equals' in assertion:
            valid &= type(value) is type(assertion['equals']) and value == assertion['equals']
        if 'one_of' in assertion:
            valid &= any(type(value) is type(option) and value == option for option in assertion['one_of'])
        if 'min' in assertion or 'max' in assertion:
            try:
                number = float(value)
                valid &= float('-inf') < number < float('inf')
                valid &= 'min' not in assertion or number >= assertion['min']
                valid &= 'max' not in assertion or number <= assertion['max']
            except (TypeError, ValueError):
                valid = False
        if not valid:
            raise AssertionError(f'subject invariant violated: {assertion!r}; observed {value!r}')


class Desktop:
    def __init__(self, scratch, timeout_ms, subject):
        import tkinter as tk
        self.tk = tk
        source = entry_bytes(subject)
        import runpy
        entry = scratch / 'trusted_subject.py'
        with entry.open('xb') as stream:
            stream.write(source)
        namespace = runpy.run_path(str(entry), run_name='fuzz_subject')
        factory = namespace.get('create_app')
        if not callable(factory):
            raise ValueError('trusted Tk entrypoint must export create_app() returning a Tk root')
        self.root = factory()
        if not isinstance(self.root, tk.Tk):
            raise ValueError('create_app() must return a Tk root')
        self.root.withdraw()
        self.callback_error = None

        def callback_error(kind, value, traceback):
            self.callback_error = f'{kind.__name__}: {value}'

        self.root.report_callback_exception = callback_error
        self.root.update_idletasks()

    def act(self, operation, value=None):
        widget = self.root.nametowidget(operation['locator'])
        action = operation['action']
        if action == 'invoke' and isinstance(widget, (self.tk.Button, self.tk.Checkbutton, self.tk.Radiobutton)):
            if str(widget.cget('state')) == 'disabled':
                raise ValueError('cannot invoke disabled widget')
            widget.invoke()
        elif action == 'fill' and isinstance(widget, self.tk.Entry):
            widget.delete(0, self.tk.END)
            widget.insert(0, value)
        elif action == 'select' and isinstance(widget, self.tk.Listbox):
            index = int(value)
            if not 0 <= index < widget.size():
                raise ValueError('list selection outside visible rows')
            widget.selection_clear(0, self.tk.END)
            widget.selection_set(index)
        else:
            raise ValueError('named widget does not support allowed native operation')
        self.root.update_idletasks()
        if self.callback_error is not None:
            raise RuntimeError('Tk subject callback failed: ' + self.callback_error)

    def observe(self, assertions):
        values = []
        for assertion in assertions:
            widget = self.root.nametowidget(assertion['locator'])
            prop = assertion['property']
            if prop == 'text':
                value = str(widget.cget('text'))
            elif prop == 'value' and isinstance(widget, self.tk.Entry):
                value = widget.get()
            elif prop == 'count' and isinstance(widget, self.tk.Listbox):
                value = widget.size()
            elif prop == 'enabled':
                value = str(widget.cget('state')) != 'disabled'
            elif prop == 'checked' and isinstance(widget, self.tk.Checkbutton):
                value = str(widget.getvar(widget.cget('variable'))) == str(widget.cget('onvalue'))
            else:
                raise ValueError('unsupported observable property for named widget')
            values.append(value)
        return values

    def close(self):
        self.root.destroy()
