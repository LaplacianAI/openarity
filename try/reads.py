"""It reads out an answer, and they talk over it. The loudspeaker is heard in the microphone, as in a room; whoever talks is heard there alone."""
import json, os, re, subprocess as sp, sys, threading, time
core, team = sys.argv[1:3]; at = '127.0.0.1:21999'; bad = []
def check(what, ok): print(('ok  ' if ok else 'BAD ') + what, flush=True); ok or bad.append(what)
said = []; t = sp.Popen([team, at], stdout=sp.PIPE, text=True)
def hears():
    for l in t.stdout:
        if l.startswith('SAID'): _, when, text = l.strip().split(' ', 2); said.append((float(when), text)); print(f'        team hears: {text}', flush=True)
threading.Thread(target=hears, daemon=True).start(); time.sleep(2)
louds = {'BlackHole 16ch': [], 'BlackHole 2ch': []}; meters = []
def meters_(device):
    m = sp.Popen(['/tmp/meter', device, '16' if '16' in device else '2'], stdout=sp.PIPE, text=True); meters.append(m)
    for l in m.stdout: a, b = l.split(); louds[device].append((float(a), float(b)))
for d in louds: threading.Thread(target=meters_, args=(d,), daemon=True).start()
def out(device): print('=== the loudspeaker is', device, sp.run(['SwitchAudioSource', '-t', 'output', '-s', device], capture_output=True, text=True).stdout.strip(), flush=True); time.sleep(3)
p = sp.Popen([core, 'run'], stdin=sp.PIPE, stdout=sp.PIPE, text=True); now = {}; talks = []
def shows():
    for l in p.stdout:
        now.clear(); now.update(json.loads(l)); v = now.get('voice') or {}
        if not talks or talks[-1][1:] != (v.get('talks', False), v.get('words', '')): talks.append((time.time(), v.get('talks', False), v.get('words', '')))
threading.Thread(target=shows, daemon=True).start()
def does(**d): p.stdin.write(json.dumps(d) + '\n'); p.stdin.flush()
def until(what, is_, most=60):
    began = time.time()
    while time.time() - began < most:
        try:
            if is_(): check(f'{what} ({time.time()-began:.1f} s)', True); return True
        except (KeyError, TypeError, AttributeError, IndexError): pass
        time.sleep(.02)
    check(f'{what}: never. It shows {json.dumps({k: now.get(k) for k in ("voice", "talk")})[:700]}', False); return False
voice = lambda: now.get('voice') or {}
until('it is linked', lambda: now['linked']['person'] == 'Dana')
until('its ear is there', lambda: 'voice' in now and not voice().get('comes'), 600); time.sleep(30)
print('reads', now['models'].get('reads'), json.dumps(now['models'].get('says'))[:300])
plain = lambda s: re.sub(r'[^a-z0-9 ]', '', s.lower()).strip()
def person(line): # by the microphone alone
    return sp.Popen(['say', '-v', 'Daniel', '-a', 'BlackHole 2ch', line])
where, both = 'BlackHole 16ch', False
def sounds(since, most=.0004): return [x for x in list(louds[where]) if x[0] > since and x[1] > most]
def spans(since): # when it was heard, with gaps of up to 0.6 s
    out = []
    for a, b in sounds(since):
        if out and a - out[-1][1] < .6: out[-1][1] = a; out[-1][2].append(b)
        else: out.append([a, a, [b]])
    return [(round(x - since, 2), round(y - since, 2), round(sum(l) / len(l), 4)) for x, y, l in out]
def asks(line='what is new'):
    n = len(said); person(line).wait(); ended = time.time(); until(f'the team hears “{line}”', lambda: len(said) > n and plain(said[n][1]).startswith(plain(line)[:6]), 20); return ended
def saw(since, most=14): return [(round(a - since, 2), b, c) for a, b, c in list(talks) if a > since][:most]
def unmute(): does(do='hear', yes=False); time.sleep(1.5); does(do='hear', yes=True); until('it hears them', lambda: voice()['on'], 30); time.sleep(1.5)
def reads_all(i):
    ended = asks(); n = len(said)
    if not until('it reads the answer out', lambda: len(sounds(ended)) > 3, 15): return
    first = sounds(ended)[0][0] - ended; time.sleep(16); print(f'   round {i}: the first word {first:.2f} s after theirs; heard {spans(ended)}'); print('   it saw:', saw(ended))
    check('it did not answer itself: ' + str(said[n:]), len(said) == n); check(f'all of it was read out: {len(sounds(ended)) * .05:.1f} s', len(sounds(ended)) * .05 > 7)
def busy(what):
    top = sp.run('top -l 2 -s 1 -n 7 -o cpu -stats command,cpu | tail -7', shell=True, capture_output=True, text=True).stdout
    print(f'   {what}, busy are:', ', '.join(' '.join(l.split()) for l in top.strip().splitlines()))
def a_knock(): # it is silent for a moment and goes on where it was
    ended = asks(); n = len(said)
    if not until('it reads the answer out', lambda: len(sounds(ended)) > 3, 15): return
    time.sleep(2); at_ = time.time(); sp.run(['/tmp/call', 'knock', 'BlackHole 2ch']); time.sleep(20); s = spans(ended); print('   a knock at', round(at_ - ended, 2), '; it was heard', s); print('   it saw:', saw(ended))
    check('it goes on after a knock', sum(b - a for a, b, _ in s) > 9 and len(said) == n)
def over_it():
    ended = asks(); n = len(said)
    if not until('it reads the answer out', lambda: len(sounds(ended)) > 3, 15): return
    time.sleep(2.5); began = time.time(); person('reply to Priya that Friday works').wait(); over = time.time()
    until('they are heard over it', lambda: len(said) > n and 'priya' in said[-1][1].lower(), 20); time.sleep(3)
    print('   they began at', round(began - ended, 2), 'and ended at', round(over - ended, 2), '; it was heard', spans(ended)); print('   it saw:', saw(ended, 20))
    print('   the team heard', said[n:]); check('and what the team is told is theirs alone', all('friday' in plain(x[1]) and 'noon' not in plain(x[1]) and 'room' not in plain(x[1]) for x in said[n:]))
    spoke = [a for a, b in list(louds['BlackHole 2ch']) if a > began and b > .0004] if where != 'BlackHole 2ch' and not both else []
    last = [a for a, b in list(louds['BlackHole 16ch']) if a > began and b > .0004]
    if spoke and last: print(f'   their first sound was {spoke[0] - began:.2f} s after they began, its last {last[-1] - began:.2f} s')
    print('   loudness from as they talk:', [(round(a - began, 2), b) for a, b in list(louds[where]) if a > began][:60:2])
    ended = asks(); n = len(said); until('it reads the answer out', lambda: len(sounds(ended)) > 3, 15); time.sleep(2); began = time.time(); person('stop').wait(); time.sleep(4)
    print('   after stop it was heard', spans(ended), 'they said it at', round(began - ended, 2)); check('a stop ends it', not sounds(time.time() - 2)); print('   it saw:', saw(ended, 20))
print('##### the loudspeaker is in the microphone, and macOS takes it out again'); where = 'BlackHole 2ch'; out(where)
for i in range(2): unmute(); reads_all(i)
print('##### headphones: nobody hears it but them'); where = 'BlackHole 16ch'; out(where); busy('muted'); unmute(); busy('while it listens'); reads_all(0); busy('while it leaves its own voice out'); reads_all(1); a_knock(); over_it()
print('##### the loudspeaker is in the microphone, and they talk there too'); both = True; b = sp.Popen(['/tmp/both']); time.sleep(6); out('Both'); unmute(); reads_all(0); reads_all(1)
ended = asks(); n = len(said); until('it reads the answer out', lambda: len(sounds(ended)) > 3, 15); time.sleep(2); person('reply to Priya that Friday works').wait(); time.sleep(14); print('   over it they said something; it was heard', spans(ended), 'and the team heard', said[n:]); print('   it saw:', saw(ended, 20)); check('nothing of that goes out', len(said) == n)
asks('open the calendar please'); time.sleep(3)
does(do='hear', yes=False); p.stdin.close(); p.wait(20); t.kill(); b.kill(); [m.kill() for m in meters]; print('BAD:', bad) if bad else print('all of it works'); sys.exit(1 if bad else 0)
