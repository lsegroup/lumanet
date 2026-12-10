// SPDX-License-Identifier: Apache-2.0

//go:build native && linux

package nativewin

/*
#cgo pkg-config: gtk+-3.0 webkit2gtk-4.1
#cgo CFLAGS: -Wno-deprecated-declarations
#include <stdlib.h>
#include <string.h>
#include <gtk/gtk.h>
#include <webkit2/webkit2.h>

extern void goOpenExternal(char *url);
extern void goClosed(void);

static GtkWidget *g_win = NULL;
static WebKitWebView *g_view = NULL;
static char *g_base = NULL;

static void run_js(const char *js) {
	if (g_view) webkit_web_view_evaluate_javascript(g_view, js, -1, NULL, NULL, NULL, NULL, NULL);
}

static void notify(const char *text) {
	char *quoted = g_strescape(text, NULL);
	char *js = g_strdup_printf("if (typeof setStatus === 'function') setStatus(\"%s\");", quoted);
	run_js(js);
	g_free(js);
	g_free(quoted);
}

static gboolean is_internal(const char *uri) {
	if (!uri) return TRUE;
	return g_str_has_prefix(uri, g_base) || g_str_has_prefix(uri, "about:") ||
	       g_str_has_prefix(uri, "data:") || g_str_has_prefix(uri, "blob:");
}

static gboolean on_policy(WebKitWebView *v, WebKitPolicyDecision *d, WebKitPolicyDecisionType t, gpointer u) {
	if (t != WEBKIT_POLICY_DECISION_TYPE_NAVIGATION_ACTION && t != WEBKIT_POLICY_DECISION_TYPE_NEW_WINDOW_ACTION) return FALSE;
	WebKitNavigationAction *a = webkit_navigation_policy_decision_get_navigation_action(WEBKIT_NAVIGATION_POLICY_DECISION(d));
	WebKitURIRequest *req = webkit_navigation_action_get_request(a);
	const char *uri = webkit_uri_request_get_uri(req);
	if (is_internal(uri)) return FALSE;
	goOpenExternal((char *)uri);
	webkit_policy_decision_ignore(d);
	return TRUE;
}

static GList *g_icon_list = NULL;
static void setup_view(WebKitWebView *v);

static void on_ready_to_show(WebKitWebView *v, gpointer u) {
	gtk_widget_show_all(gtk_widget_get_toplevel(GTK_WIDGET(v)));
}

// window.close() from the page.
static void on_close_view(WebKitWebView *v, gpointer u) {
	gtk_widget_destroy(gtk_widget_get_toplevel(GTK_WIDGET(v)));
}

// The window title follows the page title (the subject of the message in a reader window).
static void on_title(GObject *o, GParamSpec *p, gpointer u) {
	WebKitWebView *v = WEBKIT_WEB_VIEW(o);
	const char *t = webkit_web_view_get_title(v);
	GtkWidget *win = gtk_widget_get_toplevel(GTK_WIDGET(v));
	if (t && *t && GTK_IS_WINDOW(win)) gtk_window_set_title(GTK_WINDOW(win), t);
}

// A page of ours that asks for a new window (window.open: the message reader) gets a window of its own, that can be
// moved to another screen. A link to anywhere else goes to the system's browser.
static GtkWidget *on_create(WebKitWebView *v, WebKitNavigationAction *a, gpointer u) {
	WebKitURIRequest *req = webkit_navigation_action_get_request(a);
	const char *uri = webkit_uri_request_get_uri(req);
	if (uri && !is_internal(uri)) { goOpenExternal((char *)uri); return NULL; }
	GtkWidget *win = gtk_window_new(GTK_WINDOW_TOPLEVEL);
	gtk_window_set_default_size(GTK_WINDOW(win), 1100, 860);
	gtk_window_set_wmclass(GTK_WINDOW(win), "lumanet", "lumanet");
	if (g_icon_list) gtk_window_set_icon_list(GTK_WINDOW(win), g_icon_list);
	WebKitWebView *nv = WEBKIT_WEB_VIEW(webkit_web_view_new_with_related_view(v));
	setup_view(nv);
	gtk_container_add(GTK_CONTAINER(win), GTK_WIDGET(nv));
	g_signal_connect(nv, "ready-to-show", G_CALLBACK(on_ready_to_show), NULL);
	return GTK_WIDGET(nv);
}

static gboolean allowed_action(WebKitContextMenuAction a) {
	switch (a) {
	case WEBKIT_CONTEXT_MENU_ACTION_CUT:
	case WEBKIT_CONTEXT_MENU_ACTION_COPY:
	case WEBKIT_CONTEXT_MENU_ACTION_PASTE:
	case WEBKIT_CONTEXT_MENU_ACTION_DELETE:
	case WEBKIT_CONTEXT_MENU_ACTION_SELECT_ALL:
	case WEBKIT_CONTEXT_MENU_ACTION_COPY_LINK_TO_CLIPBOARD:
	case WEBKIT_CONTEXT_MENU_ACTION_SPELLING_GUESS:
	case WEBKIT_CONTEXT_MENU_ACTION_NO_GUESSES_FOUND:
	case WEBKIT_CONTEXT_MENU_ACTION_IGNORE_SPELLING:
	case WEBKIT_CONTEXT_MENU_ACTION_LEARN_SPELLING:
		return TRUE;
	default:
		return FALSE;
	}
}

// An application has no "Back / Reload / Inspect": keep only editing and spelling entries.
static gboolean on_context_menu(WebKitWebView *v, WebKitContextMenu *menu, GdkEvent *e, WebKitHitTestResult *h, gpointer u) {
	GList *items = g_list_copy(webkit_context_menu_get_items(menu));
	for (GList *l = items; l; l = l->next) {
		WebKitContextMenuItem *it = l->data;
		if (webkit_context_menu_item_is_separator(it)) continue;
		if (!allowed_action(webkit_context_menu_item_get_stock_action(it))) webkit_context_menu_remove(menu, it);
	}
	g_list_free(items);
	// drop leading, trailing and doubled separators
	for (;;) {
		gboolean changed = FALSE;
		GList *cur = webkit_context_menu_get_items(menu);
		guint n = g_list_length(cur);
		for (guint i = 0; i < n; i++) {
			WebKitContextMenuItem *it = g_list_nth_data(cur, i);
			if (!webkit_context_menu_item_is_separator(it)) continue;
			gboolean first = (i == 0), last = (i == n - 1);
			gboolean dup = (!first && webkit_context_menu_item_is_separator(g_list_nth_data(cur, i - 1)));
			if (first || last || dup) { webkit_context_menu_remove(menu, it); changed = TRUE; break; }
		}
		if (!changed) break;
	}
	return g_list_length(webkit_context_menu_get_items(menu)) == 0; // nothing left: show no menu
}

static char *unique_path(const char *dir, const char *name) {
	char *safe = g_path_get_basename(name && *name ? name : "download");
	char *path = g_build_filename(dir, safe, NULL);
	int n = 1;
	while (g_file_test(path, G_FILE_TEST_EXISTS)) {
		g_free(path);
		char *dot = strrchr(safe, '.');
		char *stem = dot && dot != safe ? g_strndup(safe, dot - safe) : g_strdup(safe);
		char *numbered = g_strdup_printf("%s (%d)%s", stem, n++, dot && dot != safe ? dot : "");
		path = g_build_filename(dir, numbered, NULL);
		g_free(stem);
		g_free(numbered);
	}
	g_free(safe);
	return path;
}

static gboolean on_decide_destination(WebKitDownload *d, const gchar *suggested, gpointer u) {
	const char *dir = g_get_user_special_dir(G_USER_DIRECTORY_DOWNLOAD);
	if (!dir) dir = g_get_home_dir();
	g_mkdir_with_parents(dir, 0700);
	char *path = unique_path(dir, suggested);
	char *uri = g_filename_to_uri(path, NULL, NULL);
	webkit_download_set_destination(d, uri);
	g_object_set_data_full(G_OBJECT(d), "lumanet-path", path, g_free);
	g_free(uri);
	return TRUE;
}

static void on_download_finished(WebKitDownload *d, gpointer u) {
	const char *path = g_object_get_data(G_OBJECT(d), "lumanet-path");
	char *msg = g_strdup_printf("Saved to %s", path ? path : "the Downloads folder");
	notify(msg);
	g_free(msg);
}

static void on_download_failed(WebKitDownload *d, GError *err, gpointer u) {
	char *msg = g_strdup_printf("The download failed: %s", err ? err->message : "unknown error");
	notify(msg);
	g_free(msg);
}

static void on_download_started(WebKitWebContext *c, WebKitDownload *d, gpointer u) {
	g_signal_connect(d, "decide-destination", G_CALLBACK(on_decide_destination), NULL);
	g_signal_connect(d, "finished", G_CALLBACK(on_download_finished), NULL);
	g_signal_connect(d, "failed", G_CALLBACK(on_download_failed), NULL);
}

static void on_destroy(GtkWidget *w, gpointer u) {
	goClosed();
	gtk_main_quit();
}

static void set_icons(const unsigned char **data, const size_t *lens, int n) {
	GList *list = NULL;
	for (int i = 0; i < n; i++) {
		GdkPixbufLoader *l = gdk_pixbuf_loader_new_with_type("png", NULL);
		if (l && gdk_pixbuf_loader_write(l, data[i], lens[i], NULL) && gdk_pixbuf_loader_close(l, NULL)) {
			GdkPixbuf *pb = gdk_pixbuf_loader_get_pixbuf(l);
			if (pb) list = g_list_append(list, g_object_ref(pb));
		}
		if (l) g_object_unref(l);
	}
	if (list) {
		gtk_window_set_icon_list(GTK_WINDOW(g_win), list);
		g_icon_list = list; // kept: every further window gets the same icons
	}
}

static void setup_view(WebKitWebView *v) {
	WebKitSettings *s = webkit_web_view_get_settings(v);
	webkit_settings_set_enable_developer_extras(s, FALSE);
	webkit_settings_set_javascript_can_open_windows_automatically(s, TRUE);
	webkit_settings_set_enable_back_forward_navigation_gestures(s, FALSE);
	webkit_settings_set_enable_write_console_messages_to_stdout(s, FALSE);
	g_signal_connect(v, "decide-policy", G_CALLBACK(on_policy), NULL);
	g_signal_connect(v, "create", G_CALLBACK(on_create), NULL);
	g_signal_connect(v, "context-menu", G_CALLBACK(on_context_menu), NULL);
	g_signal_connect(v, "close", G_CALLBACK(on_close_view), NULL);
	g_signal_connect(v, "notify::title", G_CALLBACK(on_title), NULL);
}

static int start(const char *url, const char *base, const char *title, int w, int h, const unsigned char **icons, const size_t *iconlens, int nicons) {
	g_set_prgname("lumanet");
	g_set_application_name(title);
	int argc = 0;
	if (!gtk_init_check(&argc, NULL)) return 1;
	g_base = g_strdup(base);

	g_win = gtk_window_new(GTK_WINDOW_TOPLEVEL);
	gtk_window_set_title(GTK_WINDOW(g_win), title);
	gtk_window_set_default_size(GTK_WINDOW(g_win), w, h);
	gtk_window_set_wmclass(GTK_WINDOW(g_win), "lumanet", "lumanet");
	set_icons(icons, iconlens, nicons);

	WebKitWebContext *ctx = webkit_web_context_get_default();
	webkit_web_context_set_spell_checking_enabled(ctx, TRUE);
	g_signal_connect(ctx, "download-started", G_CALLBACK(on_download_started), NULL);

	g_view = WEBKIT_WEB_VIEW(webkit_web_view_new());
	setup_view(g_view);
	g_signal_connect(g_win, "destroy", G_CALLBACK(on_destroy), NULL);

	gtk_container_add(GTK_CONTAINER(g_win), GTK_WIDGET(g_view));
	webkit_web_view_load_uri(g_view, url);
	gtk_widget_show_all(g_win);
	gtk_main();
	return 0;
}

static gboolean present_cb(gpointer u) { if (g_win) gtk_window_present(GTK_WINDOW(g_win)); return FALSE; }
static gboolean quit_cb(gpointer u) { if (g_win) gtk_widget_destroy(g_win); return FALSE; }
static gboolean js_cb(gpointer u) { run_js((char *)u); free(u); return FALSE; }
static void present(void) { g_idle_add(present_cb, NULL); }
static void quit_window(void) { g_idle_add(quit_cb, NULL); }
static void eval_js(const char *js) { g_idle_add(js_cb, strdup(js)); }
*/
import "C"

import (
	"errors"
	"runtime"
	"unsafe"
)

// Available reports whether this build contains the native window.
const Available = true

func init() { runtime.LockOSThread() } // GTK must run on the main thread

type Options struct {
	URL, Title string
	Width      int
	Height     int
	Icons      [][]byte // PNGs of several sizes
	// OpenExternal is called with a link that must open outside the application.
	OpenExternal func(url string)
	// OnClosed is called when the user closes the window.
	OnClosed func()
}

var opts Options

//export goOpenExternal
func goOpenExternal(url *C.char) {
	if opts.OpenExternal != nil {
		go opts.OpenExternal(C.GoString(url))
	}
}

//export goClosed
func goClosed() {
	if opts.OnClosed != nil {
		opts.OnClosed()
	}
}

// Run opens the window and blocks until it is closed. It must be called from the
// main goroutine.
func Run(o Options) error {
	runtime.LockOSThread()
	opts = o
	if o.Width == 0 {
		o.Width = 1400
	}
	if o.Height == 0 {
		o.Height = 900
	}
	base := o.URL
	for i, n := 0, 0; i < len(base); i++ { // keep "http://host:port"
		if base[i] == '/' {
			if n++; n == 3 {
				base = base[:i]
				break
			}
		}
	}
	cURL, cBase, cTitle := C.CString(o.URL), C.CString(base), C.CString(o.Title)
	defer C.free(unsafe.Pointer(cURL))
	defer C.free(unsafe.Pointer(cBase))
	defer C.free(unsafe.Pointer(cTitle))
	// cgo does not allow Go memory that holds pointers, so the icon table lives in C memory.
	n := len(o.Icons)
	var cIcons **C.uchar
	var cLens *C.size_t
	if n > 0 {
		ptrs := C.malloc(C.size_t(n) * C.size_t(unsafe.Sizeof(uintptr(0))))
		lens := C.malloc(C.size_t(n) * C.size_t(unsafe.Sizeof(C.size_t(0))))
		defer C.free(ptrs)
		defer C.free(lens)
		cIcons, cLens = (**C.uchar)(ptrs), (*C.size_t)(lens)
		for i, b := range o.Icons {
			p := C.CBytes(b)
			defer C.free(p)
			unsafe.Slice(cIcons, n)[i] = (*C.uchar)(p)
			unsafe.Slice(cLens, n)[i] = C.size_t(len(b))
		}
	}
	if C.start(cURL, cBase, cTitle, C.int(o.Width), C.int(o.Height), cIcons, cLens, C.int(n)) != 0 {
		return errors.New("no display is available for a window")
	}
	return nil
}

// Present brings the window to the front.
func Present() { C.present() }

// EvalJS runs a script in the page.
func EvalJS(js string) {
	c := C.CString(js)
	defer C.free(unsafe.Pointer(c))
	C.eval_js(c)
}

// Quit closes the window.
func Quit() { C.quit_window() }
