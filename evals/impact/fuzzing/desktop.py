"""Disposable Tk application driven only through its own widget commands."""
import tkinter as tk


class Desktop:
    def __init__(self, scratch, timeout_ms):
        self.root = tk.Tk()
        self.root.withdraw()
        self.root.title('Disposable workflow fuzz target')
        self.tasks = []
        self.history = []
        self.entry = tk.Entry(self.root)
        self.rows = tk.Listbox(self.root)
        self.count = tk.Label(self.root, text='0')
        self.add = tk.Button(self.root, text='Add', command=self.add_task)
        self.toggle = tk.Button(self.root, text='Complete', command=self.toggle_task)
        self.delete = tk.Button(self.root, text='Delete', command=self.delete_task)
        self.clear = tk.Button(self.root, text='Clear', command=self.clear_tasks)
        self.undo = tk.Button(self.root, text='Undo', command=self.undo_task, state=tk.DISABLED)
        for widget in (self.entry, self.add, self.rows, self.count, self.toggle, self.delete, self.clear, self.undo):
            widget.pack()
        self.render()

    def checkpoint(self):
        self.history.append(list(self.tasks))

    def render(self):
        self.rows.delete(0, tk.END)
        for text, done in self.tasks:
            self.rows.insert(tk.END, ('[x] ' if done else '[ ] ') + text)
        self.count.config(text=str(len(self.tasks)))
        self.undo.config(state=tk.NORMAL if self.history else tk.DISABLED)
        self.root.update_idletasks()

    def add_task(self):
        text = self.entry.get().strip()
        if text:
            self.checkpoint()
            self.tasks.append((text, False))
        self.entry.delete(0, tk.END)
        self.render()

    def toggle_task(self):
        selected = self.rows.curselection()
        if selected:
            self.checkpoint()
            index = selected[0]
            text, done = self.tasks[index]
            self.tasks[index] = (text, not done)
            self.render()

    def delete_task(self):
        selected = self.rows.curselection()
        if selected:
            self.checkpoint()
            del self.tasks[selected[0]]
            self.render()

    def clear_tasks(self):
        self.checkpoint()
        self.tasks.clear()
        self.render()

    def undo_task(self):
        if self.history:
            self.tasks = self.history.pop()
            self.render()

    def act(self, action):
        op = action['op']
        if op == 'add':
            self.entry.delete(0, tk.END)
            self.entry.insert(0, action['text'])
            self.add.invoke()
        elif op in ('toggle', 'delete'):
            self.rows.selection_clear(0, tk.END)
            self.rows.selection_set(action['index'])
            getattr(self, op).invoke()
        else:
            getattr(self, op).invoke()

    def observe(self):
        rows = self.rows.get(0, tk.END)
        return {'tasks': [[row[4:], row.startswith('[x] ')] for row in rows],
                'count': int(self.count.cget('text')),
                'undo': self.undo.cget('state') != tk.DISABLED,
                'input': self.entry.get()}

    def close(self):
        self.root.destroy()
