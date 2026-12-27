"""Drives the real app on a Mac nobody is at, and looks at it."""
import json, os, subprocess as sp, sys, time, pathlib
D = pathlib.Path(os.environ['BUBBLE']); APP = sys.argv[1]; bad = []
state = lambda **k: (D/'state.tmp').write_text(json.dumps({'allowed': True, 'may': True, 'talk': [], 'apps': [{'name': 'Mail', 'may': True, 'since': '2026-12-24'}], 'linked': {'server': 'https://openarity.example.com', 'team': 'Acme', 'person': 'Sam', 'answers': 'Just talk, and Max answers.'}, **k})) and os.replace(D/'state.tmp', D/'state.json')
def shot(name): time.sleep(0.9); sp.run(['screencapture', '-x', str(D/(name + '.png'))]); print('shot', name)
def did(): return (D/'did.txt').read_text() if (D/'did.txt').exists() else ''
def check(what, ok): print(('ok  ' if ok else 'BAD ') + what); ok or bad.append(what)
def until(what, f, most=6):
    began = time.time()
    while time.time() - began < most:
        if f(): return check(f'{what} ({time.time() - began:.2f} s)', True)
        time.sleep(0.02)
    check(what, False)
def keys(script): r = sp.run(['osascript', '-e', f'tell application "System Events" to {script}'], capture_output=True, text=True); r.returncode and print('osascript:', r.stderr.strip())
def ours(*a): r = sp.run([os.environ['HANDS'], str(app.pid), *a], capture_output=True, text=True); print('hands', a, r.stdout.strip()[-1500:], r.stderr.strip()[-400:]); return r.stdout
def front(): return sp.run(['osascript', '-e', 'tell application "System Events" to get name of first application process whose frontmost is true'], capture_output=True, text=True).stdout.strip()

state(linked=None, allowed=False)
app = sp.Popen([APP]); time.sleep(4); shot('1-first-start'); app.terminate(); app.wait(5)
state(); sp.run(['open', '-a', 'TextEdit']); time.sleep(3)
app = sp.Popen([APP]); time.sleep(3)
said = {'id': 1, 'kind': 'said', 'text': 'Reply to Priya that Friday works'}
state(); shot('2-at-rest'); check('the app in front is not ours: ' + front(), front() != 'Openarity')
ours('read')
steps = [{'id': 2, 'kind': 'step', 'who': 'Max', 'in': 'Mail', 'text': 'Opened “Priya Nair, Friday”', 'ms': 310}, {'id': 3, 'kind': 'now', 'who': 'Max', 'in': 'Mail', 'text': 'Presses “Reply”'}]
state(talk=[said] + steps, busy=True); shot('3-at-work')
ask = lambda n, t, **k: {'id': n, 'title': t, 'yes': 'Send', 'no': 'No', 'ring': {'x': 300, 'y': 260, 'w': 90, 'h': 28}, **k}
state(talk=[said] + steps, busy=True, ask=ask(7, '“Friday works for me.” Send it to Priya Nair?')); shot('4-question')
time.sleep(0.5); ours('press', 'Send'); until('a press on Send is told', lambda: '"answer"' in did()); print(did())
state(talk=[said] + steps, busy=True, ask=ask(7, '“Friday works for me.” Send it to Priya Nair?', ring={'x': 500, 'y': 400, 'w': 90, 'h': 28})); shot('4b-ring-moved')
state(talk=[said], busy=True)
keys('key code 49 using option down'); time.sleep(0.7); shot('5-typing')
check('⌥ space leaves the app in front: ' + front(), front() != 'Openarity')
keys('keystroke "Make it Saturday"'); time.sleep(0.6); shot('6-typed'); keys('key code 36')
until('what was typed is told', lambda: 'Make it Saturday' in did()); print(did())
time.sleep(0.5); keys('keystroke "to the note"'); time.sleep(0.6); shot('7-keys-go-back')
sp.run(['osascript', '-e', 'tell application "System Events"', '-e', 'key code 53', '-e', 'delay 0.1', '-e', 'key code 53', '-e', 'end tell']); until('esc twice stops', lambda: '"stop"' in did())
state(talk=[said, {'id': 5, 'kind': 'agent', 'who': 'Max', 'text': 'Priya asks whether **Friday** still works for you. She needs to know by noon.'}]); shot('8-answer')
n = len((D/'starts').read_text()); sp.run(['pkill', '-f', 'Helpers/openarity']); until('it is started again', lambda: len((D/'starts').read_text()) > n); time.sleep(1); shot('9-again')
state(ask={'id': 9, 'title': 'Let agents use Mail?', 'yes': 'Allow Mail', 'no': 'Not now', 'app': 'Mail', 'body': [{'text': 'Max wants to work there. Your team’s agents then read its window when you speak about it, and press and type for you.'}], 'small': 'Sending, deleting and paying ask you each time. Passwords are never read.'}); shot('10-app')
r = sp.run(['ps', '-o', 'rss=,%cpu=', '-p', str(app.pid)], capture_output=True, text=True); print('memory KB, cpu %:', r.stdout.strip())
app.terminate(); app.wait(5); time.sleep(1)
check('the program beneath ends with it', sp.run(['pgrep', '-f', 'Helpers/openarity'], capture_output=True).returncode != 0)
print('did:\n' + did()); print('BAD:', bad) if bad else print('all of it works'); sys.exit(1 if bad else 0)
