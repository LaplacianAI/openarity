"""Opens the app the way a person's Mac has it: a starter that macOS knows, the window and the core beside each other. macOS allows it nothing yet."""
import os, pathlib, shutil, subprocess as sp, sys, time
D = pathlib.Path(os.environ['BUBBLE']); built = pathlib.Path(sys.argv[1]).resolve(); home = pathlib.Path.home(); bad = []
def check(what, ok): print(('ok  ' if ok else 'BAD ') + what, flush=True); ok or bad.append(what)
def shot(name): sp.run(['screencapture', '-x', str(D/(name + '.png'))])
def running(): return sp.run('ps -axo pid=,ppid=,rss=,command= | grep -E "[O]penarity.app/Contents/MacOS|[S]upport/Openarity/build"', shell=True, capture_output=True, text=True).stdout.strip()
def script(s): r = sp.run(['osascript', '-e', s], capture_output=True, text=True); return (r.stdout + r.stderr).strip()
app = home/'Applications/Openarity.app/Contents'; (app/'MacOS').mkdir(parents=True, exist_ok=True)
sp.run(['clang', '-fobjc-arc', '-framework', 'AppKit', '-o', str(app/'MacOS/Openarity'), 'try/starter/starter.m'], check=True)
shutil.copy('try/starter/Info.plist', app/'Info.plist'); sp.run(['codesign', '--force', '--sign', '-', str(app.parent)], check=True)
build = home/'Library/Application Support/Openarity/build'; build.mkdir(parents=True, exist_ok=True)
shutil.copy(built/'Contents/MacOS/Openarity', build/'openarity'); shutil.copy(built/'Contents/Helpers/openarity', build/'openarity-core')
sp.run(['open', '-a', 'TextEdit']); time.sleep(3); sp.run(['open', str(app.parent)], check=True); time.sleep(6); shot('s1-first-start')
print(running()); check('all three run', len(running().splitlines()) == 3)
log = home/'Library/Logs/Openarity/openarity.log'; print('log:', log.read_text()[-1500:] if log.exists() else 'none')
print('windows:', script('tell application "System Events" to get {name, title of every window} of every process whose name contains "penarity"'))
print('in front:', script('tell application "System Events" to get name of first application process whose frontmost is true'))
# Opening it once more, as people do who do not see it.
sp.run(['open', str(app.parent)]); time.sleep(2); shot('s2-opened-again'); check('opened again it is still one', len(running().splitlines()) == 3)
p = [l.split()[0] for l in running().splitlines() if 'Applications/Openarity.app' in l]
if p: os.kill(int(p[0]), 15)
time.sleep(3); print(running()); check('nothing of it is left', running() == '')
print('BAD:', bad) if bad else print('all of it works'); sys.exit(1 if bad else 0)
