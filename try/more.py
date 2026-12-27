"""What the first review of the bubble asked for: a drag with a real mouse, esc while the line is open, signing out, and ⌥ space that another app has."""
import json, os, subprocess as sp, sys, time, pathlib
D = pathlib.Path(os.environ['BUBBLE']); APP = sys.argv[1]; bad = []
state = lambda **k: (D/'state.tmp').write_text(json.dumps({'allowed': True, 'may': True, 'talk': [], 'apps': [], 'linked': {'server': 'https://openarity.example.com', 'team': 'Acme', 'person': 'Sam'}, **k})) and os.replace(D/'state.tmp', D/'state.json')
def shot(name): time.sleep(0.9); sp.run(['screencapture', '-x', str(D/(name + '.png'))]); print('shot', name)
def did(): return (D/'did.txt').read_text() if (D/'did.txt').exists() else ''
def check(what, ok): print(('ok  ' if ok else 'BAD ') + what, flush=True); ok or bad.append(what)
def until(what, f, most=6):
    began = time.time()
    while time.time() - began < most:
        if f(): return check(f'{what} ({time.time() - began:.2f} s)', True)
        time.sleep(0.02)
    check(what, False)
def keys(script): r = sp.run(['osascript', '-e', f'tell application "System Events" to {script}'], capture_output=True, text=True); r.returncode and print('osascript:', r.stderr.strip())
def mouse(*a): return sp.run(['/tmp/mouse', *map(str, a)], capture_output=True, text=True).stdout
def frame(): # of the bubble, which floats above every window
    all = [list(map(float, l.split())) for l in mouse('frame', app.pid).splitlines()]; up = [f[1:] for f in all if f[0] > 0]
    return max(up, key=lambda f: f[2]) if up else [0, 0, 0, 0]
def ours(*a): r = sp.run([os.environ['HANDS'], str(app.pid), *a], capture_output=True, text=True); print('hands', a, r.stdout.strip()[-900:], r.stderr.strip()[-300:]); return r.stdout
def start():
    global app
    (D/'did.txt').unlink(missing_ok=True); app = sp.Popen([APP]); time.sleep(3)

state(); sp.run(['open', '-a', 'TextEdit']); time.sleep(2); start()
f = frame(); print('it lies at', f); shot('m1-before')
cx, cy = f[0] + f[2] / 2, f[1] + f[3] / 2
mouse('drag', cx, cy, cx - 300, cy + 200); time.sleep(0.5); g = frame(); print('and then at', g); shot('m2-dragged')
check('it goes where it is dragged', abs(g[0] - f[0] + 300) < 3 and abs(g[1] - f[1] - 200) < 3 and g[2:] == f[2:])
mouse('click', cx - 300, cy + 200); time.sleep(0.7); g = frame(); print('typing at', g); check('a click opens the line', g[3] > f[3] + 5); shot('m3-clicked')
keys('key code 53'); time.sleep(0.5); check('esc closes it', abs(frame()[3] - f[3]) < 2)

state(busy=True, talk=[{'id': 1, 'kind': 'now', 'who': 'Max', 'in': 'Mail', 'text': 'Presses “Reply”'}]); time.sleep(0.6)
keys('key code 49 using option down'); time.sleep(0.7); keys('keystroke "wait"'); time.sleep(0.3); shot('m4-typing-at-work')
sp.run(['osascript', '-e', 'tell application "System Events"', '-e', 'key code 53', '-e', 'delay 0.1', '-e', 'key code 53', '-e', 'end tell'])
until('esc twice stops, also from the line', lambda: '"stop"' in did())

(D/'did.txt').unlink(missing_ok=True); there = sp.run(['pgrep', '-x', 'TextEdit'], capture_output=True, text=True).stdout.split()[0]
print(sp.run([os.environ['HANDS'], there, 'esc'], capture_output=True, text=True).stdout.strip()); time.sleep(0.8)
check('esc twice by an agent stops nothing', '"stop"' not in did())
state(); time.sleep(0.5); sp.run(['open', '-a', str(pathlib.Path(APP).parents[2].resolve())]); time.sleep(2); shot('m5-settings')
ours('press', 'You'); time.sleep(0.6); ours('press', 'Sign out…'); time.sleep(1); shot('m6-sign-out'); said = ours('read')
check('signing out is asked first', 'unlink' not in did() and 'Agents can’t use it any more' in said)
ours('press', 'Sign out'); until('and then it is told', lambda: '"unlink"' in did()); print(did())
app.terminate(); app.wait(5)

other = sp.Popen(['/tmp/taken'], stdout=open(D/'taken.txt', 'w')); time.sleep(1.5); start()
ours('read'); keys('key code 49 using option down'); time.sleep(1); shot('m7-taken-before')
print('another had it first. That one says:', (D/'taken.txt').read_text().split('\n'), 'and here the line is open:', frame()[3] > f[3] + 5)
app.terminate(); app.wait(5); other.terminate(); other.wait(5)
start(); other = sp.Popen(['/tmp/taken'], stdout=open(D/'taken.txt', 'w')); time.sleep(1.5)
keys('key code 49 using option down'); time.sleep(1); shot('m8-taken-after')
print('another took it later. That one says:', (D/'taken.txt').read_text().split('\n'), 'and here the line is open:', frame()[3] > f[3] + 5)
app.terminate(); app.wait(5); other.terminate()
print('BAD:', bad) if bad else print('all of it works'); sys.exit(1 if bad else 0)
