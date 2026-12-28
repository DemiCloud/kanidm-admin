package app

import (
	"fmt"
	"strings"

	"github.com/DemiCloud/DemiBase/bom"
	"github.com/DemiCloud/DemiGlass/ui"
)

// Root is the whole window: menu bar, tab strip, then the selected tab. Pass
// it to the toolkit as Config.Root and call Start before the app runs.

const insecureWarning = "INSECURE: server certificates are not verified (--insecure)"

// Start binds the root to the app, builds the tabs and connects to the default
// cluster.
func (r *Root) Start(a *ui.App) {
	r.app = a
	r.title = ui.TitleBar{Icon: Icon(), Menu: &r.menu, Tip: strings.TrimSpace("Kanidm Admin " + r.Version)}
	r.openCache()
	r.log.changed = func() { a.Post(func() {}) }
	r.log.start(r.cfg.StateDir)
	r.logs = newLogView(r)
	r.overview = &overview{r: r}
	users, groups := newUsersPage(r), newGroupsPage(r)
	r.users, r.groups, r.clients = users, groups, newClientsPage(r)
	r.syncs = newSyncPage(r)
	r.pages = []*listPage{nil, users, groups, r.clients, newApplicationsPage(r), r.syncs, newRecyclePage(r), nil}
	r.tabs = ui.Tabs{Titles: []string{"Overview", "Users", "Groups", "Clients", applicationTitle, syncTitle, "Recycle bin", logTitle}}
	r.tabs.Pages = []ui.View{r.overview}
	for _, p := range r.pages[1 : len(r.pages)-1] {
		r.tabs.Pages = append(r.tabs.Pages, p)
	}
	r.tabs.Pages = append(r.tabs.Pages, r.logs)
	r.loadState()
	r.applyTheme()
	if cl, ok := r.cfg.DefaultCluster(); ok {
		r.Connect(cl)
	}
	r.watchExpiry()
}

// Close writes what is still pending; call it once the app has stopped.
func (r *Root) Close() { r.log.flush() }

// page is the selected list page, or nil on the overview and the log.
func (r *Root) page() *listPage { return r.pages[r.tabs.Selected] }

// HitTest is the window's ui.Config.HitTest: the menu row doubles as the title
// bar.
func (r *Root) HitTest(x, y int32) ui.HitRegion { return r.title.HitTest(x, y) }

// Draw implements ui.View.
func (r *Root) Draw(c *ui.Canvas, rect ui.Rect) {
	if r.app == nil {
		return // a frame before Start
	}
	h := c.Rows(36, 1)
	r.menu.Menus = r.menus()
	r.title.Draw(c, ui.Rect{X: rect.X, Y: rect.Y, W: rect.W, H: h})
	top := h
	if r.Insecure {
		bar := ui.Rect{X: rect.X, Y: rect.Y + top, W: rect.W, H: c.Rows(28, 1)}
		c.Fill(bar, ui.RGBA{R: 170, G: 30, B: 30, A: 255})
		c.Text(c.Ellipsize(insecureWarning, max(bar.W-c.Cols(16, 2), 0), 14, true),
			bar.X+c.Cols(8, 1), bar.Y+(bar.H-c.LineHeight(14, true))/2, 14, true, ui.RGBA{R: 255, G: 255, B: 255, A: 255})
		top += bar.H
	}
	r.updateBar()
	bottom := r.bar.Height(c)
	r.tabs.Draw(c, ui.Rect{X: rect.X, Y: rect.Y + top, W: rect.W, H: rect.H - top - bottom})
	r.bar.Draw(c, ui.Rect{X: rect.X, Y: rect.Y + rect.H - bottom, W: rect.W, H: bottom})
	r.updateTitle()
	r.saveState()
}

// Event implements ui.View.
func (r *Root) Event(e ui.Event) bool {
	if r.app == nil {
		return false
	}
	if r.menu.Event(e) {
		return true
	}
	if e.Kind == ui.EventKey && e.Key == ui.KeyF5 {
		r.refresh()
		return true
	}
	if r.tabs.Event(e) {
		return true
	}
	if e.Kind == ui.EventKey && e.Ctrl && e.Key == ui.KeyZ {
		r.undo()
		return true
	}
	return false
}

// refresh reloads the selected tab.
func (r *Root) refresh() {
	if p := r.page(); p != nil {
		p.reload()
	} else if r.tabs.Selected == 0 {
		r.overview.probe()
		r.overview.reload()
	}
}

func (r *Root) menus() []ui.Menu {
	return []ui.Menu{
		{Label: "&File", Items: r.fileMenu()},
		{Label: "&Edit", Items: r.editMenu()},
		{Label: "&View", Items: r.viewMenu()},
		{Label: "&Settings", Items: []ui.MenuItem{
			{Label: "Edit &clusters…", Do: r.editClusters},
			{Label: "&Settings…", Do: r.settings},
			{Label: "&Preview changes", Checked: r.prefs.PreviewChanges, Do: func() { r.prefs.PreviewChanges = !r.prefs.PreviewChanges }},
		}},
		{Label: "&Help", Items: []ui.MenuItem{
			{Label: "Connection &status", Do: r.status},
			{Label: "&Diagnostic report…", Do: r.diagnostics},
			{Separator: true},
			{Label: "Software &bill of materials", Do: r.sbom},
			{Label: "&About Kanidm Admin", Do: r.about},
		}},
	}
}

func (r *Root) fileMenu() []ui.MenuItem {
	active, st, _ := r.snapshot()
	var conn []ui.MenuItem
	for _, cl := range r.cfg.Clusters {
		cl := cl
		// The dot is the cluster's colour; without one, the active one's state.
		it := ui.MenuItem{Label: r.clusterLabel(cl.Name), Do: func() { r.Connect(cl) }, Dot: colourOf(cl.Colour)}
		if cl.Name == active {
			it.Label = fmt.Sprintf("%s (%s)", cl.Name, st)
			if cl.Environment != "" {
				it.Label = fmt.Sprintf("%s (%s, %s)", cl.Name, cl.Environment, st)
			}
			if it.Dot.A == 0 {
				it.Dot = st.dot()
			}
		}
		conn = append(conn, it)
	}
	if len(conn) == 0 {
		conn = []ui.MenuItem{{Label: "No clusters configured", Disabled: true}}
	}
	_, client := r.signedIn()
	return []ui.MenuItem{
		{Label: "&Connect", Sub: conn},
		{Label: "&Disconnect", Disabled: active == "", Do: r.Disconnect},
		{Separator: true},
		{Label: "Sign &in", Disabled: client != nil || st != ready, Do: func() { r.login(false, nil) }},
		{Label: "Sign &out", Disabled: client == nil, Do: r.signOut},
		{Separator: true},
		{Label: "&Quit", Do: r.app.Quit},
	}
}

// editMenu offers what can be done on the selected tab: create, and act on the
// selected entry.
func (r *Root) editMenu() []ui.MenuItem {
	undo := ui.MenuItem{Label: "&Undo", Shortcut: "Ctrl+Z", Disabled: true}
	if ch, ok := r.lastChange(); ok {
		undo = ui.MenuItem{Label: "&Undo " + strings.ReplaceAll(ch.what, "&", "&&"), Shortcut: "Ctrl+Z", Do: r.undo}
	}
	history := ui.MenuItem{Label: "Undo &history…", Do: r.showHistory}
	p := r.page()
	if p == nil {
		return append([]ui.MenuItem{undo, history}, r.systemMenu()...)
	}
	create := p.newItems()
	items := []ui.MenuItem{
		undo,
		history,
		{Separator: true},
		{Label: "&New", Disabled: create == nil, Sub: create},
		{Label: "&Find", Do: func() { p.find = true }},
		{Separator: true},
	}
	e, ok := p.current()
	if !ok {
		items = append(items, ui.MenuItem{Label: "Nothing selected", Disabled: true})
	} else {
		items = append(items, p.entryMenu(p.cluster, e)...)
	}
	return append(items, r.systemMenu()...)
}

// systemMenu is what of the Edit menu concerns the server, not an entry.
func (r *Root) systemMenu() []ui.MenuItem {
	cluster, client := r.signedIn()
	return []ui.MenuItem{
		{Separator: true},
		{Label: "Domain se&ttings…", Disabled: client == nil, Do: func() { r.openDomain(cluster) }},
		{Label: "Password &badlist…", Disabled: client == nil, Do: func() { r.passwordBadlist(cluster) }},
		{Label: "Denied na&mes…", Disabled: client == nil, Do: func() { r.deniedNames(cluster) }},
		{Label: "Message &queue…", Disabled: client == nil, Do: func() { r.messageQueue(cluster) }},
		{Label: "Server featu&res…", Disabled: client == nil, Do: func() { r.serverFeatures(cluster) }},
		{Label: "Ra&w entries…", Disabled: client == nil, Do: func() { r.rawEntries(cluster) }},
		{Label: "Export &graph…", Disabled: client == nil, Do: func() { r.saveGraph(cluster) }},
		{Label: "Save API descr&iption…", Disabled: client == nil, Do: func() { r.saveAPIDescription(cluster) }},
	}
}

func (r *Root) viewMenu() []ui.MenuItem {
	var items []ui.MenuItem
	for i, title := range r.tabs.Titles {
		items = append(items, ui.MenuItem{Label: title, Radio: true, Checked: i == r.tabs.Selected, Do: func() { r.tabs.Select(i) }})
	}
	var columns []ui.MenuItem
	if p := r.page(); p != nil && !p.inTree() {
		columns = p.table.ColumnItems()
	}
	flip := func(on *bool) func() {
		return func() {
			*on = !*on
			r.users.apply()
			r.groups.apply()
		}
	}
	return append(items,
		ui.MenuItem{Separator: true},
		ui.MenuItem{Label: "&Refresh", Shortcut: "F5", Do: r.refresh},
		ui.MenuItem{Label: "&Columns", Disabled: columns == nil, Sub: columns},
		ui.MenuItem{Separator: true},
		ui.MenuItem{Label: "Show service &accounts", Checked: r.prefs.ServiceAccounts, Do: flip(&r.prefs.ServiceAccounts)},
		ui.MenuItem{Label: "Show &built-in entries", Checked: r.prefs.BuiltIns, Do: flip(&r.prefs.BuiltIns)},
		ui.MenuItem{Label: "Group &tree", Checked: r.prefs.GroupTree, Do: flip(&r.prefs.GroupTree)},
	)
}

// sbom shows what the running program is built from.
func (r *Root) sbom() {
	var parts []ui.Component
	for _, c := range bom.List(bom.Component{Name: "Kanidm Admin", Version: r.Version, URL: "https://github.com/DemiCloud/kanidm-admin"}) {
		parts = append(parts, ui.Component{Name: c.Name, Version: c.Version, URL: c.URL, Missing: c.Missing})
	}
	r.app.BillOfMaterials(parts)
}

func (r *Root) about() {
	r.app.About(ui.AboutInfo{
		Name:        "Kanidm Admin",
		Version:     r.Version,
		Description: "Config: " + r.cfg.Path,
		URL:         "https://github.com/DemiCloud/kanidm-admin",
	})
}
