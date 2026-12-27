"""Break each guard of the Mac's hands once, and see a test fail. Those that take another program are marked and left to GitHub's Mac."""
import sys,os
S=''
C='mac/hands/ax.c'; H='mac/hands/hands.go'; R='mac/hands/read.go'; P='mac/hands/press.go'; W='mac/hands/write.go'; K='mac/hands/keys.go'; A='mac/hands/apps.go'
M=[
 # reading
 ('what a password box holds is asked',C,'	else if (!same(it->subrole, "AXSecureTextField")) {','	else {'),
 ('a password is a field',R,', "AXSecureTextField": screen.Password',''),
 ('what does not show is read',C,'	if (out || title || is(it.role, trim)','	if (title || is(it.role, trim)'),
 ('all rows are asked for',C,'	else if (!page && is(it.role, lists) && (rows','	else if (0 && (rows'),
 ('the title is said twice',C,'	if (out || title || is(it.role, trim)','	if (out || is(it.role, trim)'),
 ('the box in front is the window',C,'		int box = CFEqual(role, kAXSheetRole);','		int box = 0;'),
 ('a box has no name',R,'					items[p].Name = t.Value\n','					_ = t.Value\n'),
 ('a box is named after its last words',R,'	for i := len(items) - 1; i > 0; i-- {','	for i := 1; i < len(items); i++ {'),
 ('who gets it is not told',C,'		if (is(it->role, boxes)) it->value = spelled(say[VALUE], say[KIDS]);\n',''),
 ('names run together',C,'CFStringAppend(s, CFSTR(", "));','CFStringAppend(s, CFSTR(" "));'),
 ('nothing has the cursor',C,'	it->focused = all->cursor && CFEqual(all->cursor, el);','	it->focused = 0;'),
 ('a tick is not told',C,'	if (is(it->role, ticks)) it->on = number(say[VALUE], -1);','	if (is(it->role, ticks)) it->on = -1;'),
 ('grey is not told',C,'	it->enabled = isYes(say[ENABLED], 1);\n	it->focused','	it->enabled = 1;\n	it->focused'),
 ('a window that is not there is one',R,'	if err == nil && r.of.n == 0 {\n		err = act.ErrNoWindow\n	}\n',''),
 ('what was read is held for ever',H,'	runtime.AddCleanup(r, func(all C.ax_items) { C.ax_free(all) }, all)\n',''),
 ('the texts are held for ever',C,'free(it.role); free(it.subrole); free(it.name);','free(it.role); free(it.subrole);'),
 ('the things are held for ever',C,'		CFRelease(it.el);\n		free(it.role)','		free(it.role)'),
 ('what is left out is held for ever',C,'	last.list[0] = all->list[--all->n];\n	ax_free(last);','	--all->n; free(last.list);'),
 ('a text loses its end at a sign of none',C,'	for (CFIndex i = 0; i < used; i++) if (!s[i]) s[i] = \' \';\n',''),
 ('half a window is a window',R,'	if r.of.cut != 0 {\n		return errStuck\n	}\n',''),
 # menus
 ('their pages are told',C,'(!own || depth == 1 || key)','(1 || key)'),
 ('their files are told',C,'!name || (!leftOut(name, depth) &&','!name || (1 &&'),
 ('keys are looked for in what is told',R,'	all, err := menus(ctx, app, true)','	all, err := menus(ctx, app, false)'),
 ('no command has keys',R,'		if k, ok := keysOf(it); ok {','		if k, ok := keysOf(it); ok && false {'),
 ('⌘ is held with each',K,'	if it.mods&8 == 0 {','	if true {'),
 ('shift is option',K,'{1: steps.Shift, 2: steps.Option, 4: steps.Control}','{1: steps.Option, 2: steps.Shift, 4: steps.Control}'),
 ('signs have no name',K,'	if name, ok := signs[k.Key]; ok {\n		k.Key = name\n	}\n',''),
 # pressing
 ('a yes counts for whatever is there',P,'		if !holding(boxes) {\n			return act.ErrChanged\n		}\n',''),
 ('another button is pressed',P,'!ok || !now.Enabled || !samelyCalled(it, now)','!ok || !now.Enabled'),
 ('a grey button is pressed',P,'!ok || !now.Enabled || !samelyCalled(it, now)','!ok || !samelyCalled(it, now)'),
 ('numbers make it another',P,'			if unicode.IsDigit(r) {\n','			if unicode.IsDigit(r) && false {\n'),
 ('a field is pressed',P,'	case it.Kind.TakesText():\n		return why(C.ax_cursor(C.int(app.PID), el))\n',''),
 ('a row is pressed',P,'	case it.Kind == screen.Row:\n		return why(C.ax_pick(el))\n',''),
 ('an answer to a press counts',C,'	AXUIElementPerformAction(el, action);\n	AXUIElementSetMessagingTimeout(el, 0); // as for all others\n	return kAXErrorSuccess;','	e = AXUIElementPerformAction(el, action);\n	AXUIElementSetMessagingTimeout(el, 0); // as for all others\n	return e;'),
 ('what is not offered is done',C,'	int e = offers(el, action);\n	if (e) return e;\n','	int e = offers(el, action); (void)e;\n'),
 ('what is not taken is given',C,'	int e = takes(el, what);\n	if (!e) ','	int e = takes(el, what) * 0;\n	if (!e) '),
 ('a file is opened by its row alone',C,'	CFTypeRef kids = e == kAXErrorActionUnsupported && depth < 4 ?','	CFTypeRef kids = e == kAXErrorActionUnsupported && depth < 0 ?'),
 ('it scrolls in its own time',C,'	if (at >= 0 && shows > 0 && all > shows) {','	if (0) {'),
 ('up is down',C,'(up ? -0.85 : 0.85)','(up ? 0.85 : -0.85)'),
 ('any part is scrolled',P,'&& size > most {','&& most == 0 {'),
 # writing
 ('a password is written',W,'	if field.Kind == screen.Password {\n		return errSecret\n	}\n',''),
 ('it is all replaced',W,'	from, count = units(was, keep), length(was)','	from, count = 0, length(was)'),
 ('a sign is one',W,'		n += utf16.RuneLen(r)\n','		n++\n		_ = utf16.RuneLen(r)\n'),
 ('less than what stays is enough',W,'	if letters > 0 {\n		return -1\n	}\n',''),
 ('names count as their letters',W,'	if n := int(C.ax_length(el)); n >= 0 && n != count {','	if n := int(C.ax_length(el)); n >= 0 && n != count && false {'),
 ('it is there already, and written',W,'	if words.Same(string([]rune(was)[:keep])+s, was) {\n		return nil\n	}\n',''),
 ('it is put in and the app is not told',W,'		func(el C.AXUIElementRef) error { return replace(app, el, from, count, s, web) },\n',''),
 ('it is written twice',W,'		if there, err := h.arrives(ctx, field, was); there || err != nil {\n			return err\n		}\n','		if _, err := h.arrives(ctx, field, was); err != nil {\n			return err\n		}\n'),
 ('it is written where the cursor was',W,'	if err := why(C.ax_mark(el, C.long(from), C.long(count))); err != nil {\n		return err\n	}\n	c := C.CString(s)','	c := C.CString(s)'),
 # keys
 ('return does not look first',K,'		if !holding(boxes) {\n			return act.ErrChanged\n		}\n',''),
 ('return is a key alone',K,'	if k == (steps.Keys{Key: "return"}) && field.Kind != screen.Document {','	if false {'),
 ('it goes back where there is nothing',K,'		if !it.Enabled {\n			return errors.New("there is nothing to go back to")\n		}\n',''),
 ('back is forward',K,'Key: "[", Mods: steps.Main}','Key: "]", Mods: steps.Main}'),
 # the first thread
 ('it is done though it was stopped',H,'		if begun = ctx.Err() == nil; begun {','		if begun = true; begun {'),
 ('a look goes on though it was stopped',H,'	case <-ctx.Done():\n		var none T\n		return none, ctx.Err()\n','	case <-context.Background().Done():\n		var none T\n		return none, ctx.Err()\n'),
 # apps
 ('the first that ends in it',A,'				case words.Fold(called(p)) == words.Fold(name):\n					return p, true\n',''),
 ('an app that is no app',A,'				case filepath.Ext(p) != ".app":\n',''),
 ('no app in a folder',A,'[]string{"", "*.app", "*/*.app"}','[]string{"", "*.app"}'),
 ('nothing is out of bounds',A,'	case never.MatchString(id):\n		return act.Locked\n',''),
 ('whatever ends so is out of bounds',A,'`(?i)^(?:com','`(?i)(?:com'),
]
# those that take another program: SCREEN=1, on GitHub's Mac
if os.environ.get('SCREEN'):
    M=[
 ('it is written twice',W,'		if there, err := h.arrives(ctx, field, was); there || err != nil {\n			return err\n		}\n','		if _, err := h.arrives(ctx, field, was); err != nil {\n			return err\n		}\n'),
 ('a page does no operations',W,'	if web {\n		return why(C.ax_operate','	if web && false {\n		return why(C.ax_operate'),
 ('new words have the capitals of the old',C,'	if (!e && marked) e = operate(page, CFSTR(""));\n',''),
 ('how it was set is lost',W,'		if from > 0 && (!web || C.ax_styled(el) != 0) {\n','		if from > 0 && !web {\n'),
 ('it is clicked through what covers it',C,'	if (whose != pid) return 1;\n','	(void)whose; (void)pid;\n'),
 ('the pointer stays there',C,'	CGWarpMouseCursorPosition(back);\n','	(void)back;\n'),
 ('a line break is typed',W,'steps.Letters(s)','s'),
 ('Chrome is not asked',A,'			C.ax_wake(C.int(app.PID), 1) // Chrome says no and does it all the same\n',''),
 ('an app that hangs is waited for',H,'	C.ax_patience(C.float(answersIn.Seconds()))\n','	C.ax_patience(C.float(20))\n	_ = answersIn\n'),
 ('keys have nothing held',K,'		if k.Mods&mod != 0 {\n','		if k.Mods&mod != 0 && false {\n'),
 ('any keyboard is an American one',K,'		if code = C.apps_key(sign); code < 0 {','		if code = 0; code < 0 {'),
 ('what is in front is not known',A,'	return look(ctx, func() act.App { app, _ := h.app(C.apps_front()); return app })','	return look(ctx, func() act.App { return act.App{} })'),
 ]
import mut
mut.run(os.path.abspath(os.environ['TREE']), M, set(sys.argv[1:]))
