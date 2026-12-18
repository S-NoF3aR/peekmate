// Thin bindings to the public GTK 3, Cairo, GLib, and libwebp ABIs.
package main

import (
	"errors"
	"fmt"
	"github.com/ebitengine/purego"
	"reflect"
	"unsafe"
)

type handle = uintptr
type rectangle struct{ X, Y, W, H int32 }

var gtk struct {
	AppNew       func(string, uint32) handle               `sym:"gtk_application_new"`
	WindowNew    func(int32) handle                        `sym:"gtk_window_new"`
	SetApp       func(handle, handle)                      `sym:"gtk_window_set_application"`
	Title        func(handle, string)                      `sym:"gtk_window_set_title"`
	Decorated    func(handle, int32)                       `sym:"gtk_window_set_decorated"`
	Resizable    func(handle, int32)                       `sym:"gtk_window_set_resizable"`
	FocusOnMap   func(handle, int32)                       `sym:"gtk_window_set_focus_on_map"`
	AcceptFocus  func(handle, int32)                       `sym:"gtk_window_set_accept_focus"`
	SkipTaskbar  func(handle, int32)                       `sym:"gtk_window_set_skip_taskbar_hint"`
	SkipPager    func(handle, int32)                       `sym:"gtk_window_set_skip_pager_hint"`
	KeepAbove    func(handle, int32)                       `sym:"gtk_window_set_keep_above"`
	Paintable    func(handle, int32)                       `sym:"gtk_widget_set_app_paintable"`
	Screen       func(handle) handle                       `sym:"gtk_widget_get_screen"`
	Display      func(handle) handle                       `sym:"gtk_widget_get_display"`
	SetVisual    func(handle, handle)                      `sym:"gtk_widget_set_visual"`
	NativeWindow func(handle) handle                       `sym:"gtk_widget_get_window"`
	AddEvents    func(handle, int32)                       `sym:"gtk_widget_add_events"`
	SizeRequest  func(handle, int32, int32)                `sym:"gtk_widget_set_size_request"`
	Resize       func(handle, int32, int32)                `sym:"gtk_window_resize"`
	Move         func(handle, int32, int32)                `sym:"gtk_window_move"`
	BeginMove    func(handle, int32, int32, int32, uint32) `sym:"gtk_window_begin_move_drag"`
	Width        func(handle) int32                        `sym:"gtk_widget_get_allocated_width"`
	Height       func(handle) int32                        `sym:"gtk_widget_get_allocated_height"`
	ShowAll      func(handle)                              `sym:"gtk_widget_show_all"`
	Destroy      func(handle)                              `sym:"gtk_widget_destroy"`
	Redraw       func(handle)                              `sym:"gtk_widget_queue_draw"`
	MenuNew      func() handle                             `sym:"gtk_menu_new"`
	MenuAppend   func(handle, handle)                      `sym:"gtk_menu_shell_append"`
	MenuItem     func(string) handle                       `sym:"gtk_menu_item_new_with_label"`
	RadioItem    func(handle, string) handle               `sym:"gtk_radio_menu_item_new_with_label_from_widget"`
	SetChecked   func(handle, int32)                       `sym:"gtk_check_menu_item_set_active"`
	Checked      func(handle) int32                        `sym:"gtk_check_menu_item_get_active"`
	Submenu      func(handle, handle)                      `sym:"gtk_menu_item_set_submenu"`
	Separator    func() handle                             `sym:"gtk_separator_menu_item_new"`
	MenuAttach   func(handle, handle, handle)              `sym:"gtk_menu_attach_to_widget"`
	Popup        func(handle, handle)                      `sym:"gtk_menu_popup_at_pointer"`
	CheckItem    func(string) handle                       `sym:"gtk_check_menu_item_new_with_label"`
	SetLabel     func(handle, string)                      `sym:"gtk_menu_item_set_label"`
	Sensitive    func(handle, int32)                       `sym:"gtk_widget_set_sensitive"`
	// The speech bubble; see bubble.go.
	LabelNew      func(string) handle              `sym:"gtk_label_new"`
	LabelText     func(handle, string)             `sym:"gtk_label_set_text"`
	LabelWrap     func(handle, int32)              `sym:"gtk_label_set_line_wrap"`
	LabelWrapMode func(handle, int32)              `sym:"gtk_label_set_line_wrap_mode"`
	LabelMaxChars func(handle, int32)              `sym:"gtk_label_set_max_width_chars"`
	LabelAlign    func(handle, float32)            `sym:"gtk_label_set_xalign"`
	TextColor     func(handle, int32, *[4]float64) `sym:"gtk_widget_override_color"`
	MarginStart   func(handle, int32)              `sym:"gtk_widget_set_margin_start"`
	MarginEnd     func(handle, int32)              `sym:"gtk_widget_set_margin_end"`
	MarginTop     func(handle, int32)              `sym:"gtk_widget_set_margin_top"`
	MarginBottom  func(handle, int32)              `sym:"gtk_widget_set_margin_bottom"`
	Add           func(handle, handle)             `sym:"gtk_container_add"`
	Hide          func(handle)                     `sym:"gtk_widget_hide"`
	PreferredSize func(handle, handle, *[2]int32)  `sym:"gtk_widget_get_preferred_size"`
}
var gdk struct {
	RGBAVisual     func(handle) handle                      `sym:"gdk_screen_get_rgba_visual"`
	Composited     func(handle) int32                       `sym:"gdk_screen_is_composited"`
	X11Type        func() handle                            `sym:"gdk_x11_display_get_type"`
	PrimaryMonitor func(handle) handle                      `sym:"gdk_display_get_primary_monitor"`
	Monitor        func(handle, int32) handle               `sym:"gdk_display_get_monitor"`
	Workarea       func(handle, *rectangle)                 `sym:"gdk_monitor_get_workarea"`
	MonitorAt      func(handle, handle) handle              `sym:"gdk_display_get_monitor_at_window"`
	Seat           func(handle) handle                      `sym:"gdk_display_get_default_seat"`
	Pointer        func(handle) handle                      `sym:"gdk_seat_get_pointer"`
	Position       func(handle, handle, *float64, *float64) `sym:"gdk_device_get_position_double"`
	Origin         func(handle, *int32, *int32) int32       `sym:"gdk_window_get_origin"`
	EventType      func(handle) int32                       `sym:"gdk_event_get_event_type"`
	Button         func(handle, *uint32) int32              `sym:"gdk_event_get_button"`
	Modifiers      func(handle, *uint32) int32              `sym:"gdk_event_get_state"`
	RootCoords     func(handle, *float64, *float64) int32   `sym:"gdk_event_get_root_coords"`
	Coords         func(handle, *float64, *float64) int32   `sym:"gdk_event_get_coords"`
	EventTime      func(handle) uint32                      `sym:"gdk_event_get_time"`
	WindowMenu     func(handle, handle) int32               `sym:"gdk_window_show_window_menu"`
	SurfaceRegion  func(handle) handle                      `sym:"gdk_cairo_region_create_from_surface"`
	InputRegion    func(handle, handle, int32, int32)       `sym:"gdk_window_input_shape_combine_region"`
}
var gio struct {
	Bus   func(int32, handle, handle) handle                                                                 `sym:"g_bus_get_sync"`
	Call  func(handle, string, string, string, string, handle, handle, uint32, int32, handle, handle) handle `sym:"g_dbus_connection_call_sync"`
	Run   func(handle, int32, []*byte) int32                                                                 `sym:"g_application_run"`
	Args  func(handle, *int32) **byte                                                                        `sym:"g_application_command_line_get_arguments"`
	Print func(handle, string, string)                                                                       `sym:"g_application_command_line_print"`
	Error func(handle, string, string)                                                                       `sym:"g_application_command_line_printerr"`
	// The portal code below runs on its own connection; see shortcut.go.
	BusAddress  func(int32, handle, **gError) *byte                                                                  `sym:"g_dbus_address_get_for_bus_sync"`
	Connect     func(*byte, uint32, handle, handle, **gError) handle                                                 `sym:"g_dbus_connection_new_for_address_sync"`
	UniqueName  func(handle) *byte                                                                                   `sym:"g_dbus_connection_get_unique_name"`
	Subscribe   func(handle, string, string, string, handle, handle, uint32, handle, handle, handle) uint32          `sym:"g_dbus_connection_signal_subscribe"`
	Unsubscribe func(handle, uint32)                                                                                 `sym:"g_dbus_connection_signal_unsubscribe"`
	CallErr     func(handle, string, string, string, string, handle, handle, uint32, int32, handle, **gError) handle `sym:"g_dbus_connection_call_sync"`
}
var glib struct {
	StringVariant func(string) handle                                   `sym:"g_variant_new_string"`
	Tuple         func([]handle, uintptr) handle                        `sym:"g_variant_new_tuple"`
	Child         func(handle, uintptr) handle                          `sym:"g_variant_get_child_value"`
	Boolean       func(handle) int32                                    `sym:"g_variant_get_boolean"`
	FreeVariant   func(handle)                                          `sym:"g_variant_unref"`
	Parse         func(handle, string, handle, handle, **gError) handle `sym:"g_variant_parse"`
	Lookup        func(handle, string, handle) handle                   `sym:"g_variant_lookup_value"`
	String        func(handle, handle) *byte                            `sym:"g_variant_get_string"`
	Uint32        func(handle) uint32                                   `sym:"g_variant_get_uint32"`
	Children      func(handle) uintptr                                  `sym:"g_variant_n_children"`
	Free          func(*byte)                                           `sym:"g_free"`
	FreeError     func(*gError)                                         `sym:"g_error_free"`
	SetName       func(string)                                          `sym:"g_set_application_name"`
	SetProgname   func(string)                                          `sym:"g_set_prgname"`
	FreeStrings   func(**byte)                                          `sym:"g_strfreev"`
	Timeout       func(uint32, handle, handle) uint32                   `sym:"g_timeout_add"`
	RemoveSource  func(uint32) int32                                    `sym:"g_source_remove"`
}
var gobject struct {
	Connect func(handle, string, handle, handle, handle, uint32) uint64 `sym:"g_signal_connect_data"`
	IsA     func(handle, handle) int32                                  `sym:"g_type_check_instance_is_a"`
	Unref   func(handle)                                                `sym:"g_object_unref"`
}
var cairo struct {
	Image        func(int32, int32, int32) handle                          `sym:"cairo_image_surface_create"`
	Pixels       func(handle) *uint32                                      `sym:"cairo_image_surface_get_data"`
	Stride       func(handle) int32                                        `sym:"cairo_image_surface_get_stride"`
	Status       func(handle) int32                                        `sym:"cairo_surface_status"`
	Flush        func(handle)                                              `sym:"cairo_surface_flush"`
	Dirty        func(handle)                                              `sym:"cairo_surface_mark_dirty"`
	FreeSurface  func(handle)                                              `sym:"cairo_surface_destroy"`
	Context      func(handle) handle                                       `sym:"cairo_create"`
	FreeContext  func(handle)                                              `sym:"cairo_destroy"`
	Save         func(handle)                                              `sym:"cairo_save"`
	Restore      func(handle)                                              `sym:"cairo_restore"`
	Operator     func(handle, int32)                                       `sym:"cairo_set_operator"`
	Scale        func(handle, float64, float64)                            `sym:"cairo_scale"`
	Source       func(handle, handle, float64, float64)                    `sym:"cairo_set_source_surface"`
	Paint        func(handle)                                              `sym:"cairo_paint"`
	Color        func(handle, float64, float64, float64, float64)          `sym:"cairo_set_source_rgba"`
	Arc          func(handle, float64, float64, float64, float64, float64) `sym:"cairo_arc"`
	LineTo       func(handle, float64, float64)                            `sym:"cairo_line_to"`
	ClosePath    func(handle)                                              `sym:"cairo_close_path"`
	FillPreserve func(handle)                                              `sym:"cairo_fill_preserve"`
	LineWidth    func(handle, float64)                                     `sym:"cairo_set_line_width"`
	Stroke       func(handle)                                              `sym:"cairo_stroke"`
	Region       func() handle                                             `sym:"cairo_region_create"`
	RegionRects  func(*rectangle, int32) handle                            `sym:"cairo_region_create_rectangles"`
	EqualRegion  func(handle, handle) int32                                `sym:"cairo_region_equal"`
	FreeRegion   func(handle)                                              `sym:"cairo_region_destroy"`
	WritePNG     func(handle, string) int32                                `sym:"cairo_surface_write_to_png"`
}

type webpData struct {
	Bytes *byte
	Size  uintptr
}
type webpInfo struct {
	Width, Height, Loops, Background, Frames uint32
	Padding                                  [4]uint32
}

var webp struct {
	New    func(*webpData, handle, int32) handle `sym:"WebPAnimDecoderNewInternal"`
	Info   func(handle, *webpInfo) int32         `sym:"WebPAnimDecoderGetInfo"`
	Next   func(handle, **byte, *int32) int32    `sym:"WebPAnimDecoderGetNext"`
	Reset  func(handle)                          `sym:"WebPAnimDecoderReset"`
	Delete func(handle)                          `sym:"WebPAnimDecoderDelete"`
}

func loadLibrary(name string, table any) error {
	lib, err := purego.Dlopen(name, purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		return fmt.Errorf("load %s: %w", name, err)
	}
	value := reflect.ValueOf(table).Elem()
	for i := 0; i < value.NumField(); i++ {
		symbol := value.Type().Field(i).Tag.Get("sym")
		addr, err := purego.Dlsym(lib, symbol)
		if err != nil {
			return fmt.Errorf("%s in %s: %w", symbol, name, err)
		}
		purego.RegisterFunc(value.Field(i).Addr().Interface(), addr)
	}
	return nil
}

func loadNative() error {
	libs := []struct {
		name  string
		table any
	}{
		{"libglib-2.0.so.0", &glib}, {"libgobject-2.0.so.0", &gobject}, {"libgio-2.0.so.0", &gio},
		{"libgtk-3.so.0", &gtk}, {"libgdk-3.so.0", &gdk}, {"libcairo.so.2", &cairo}, {"libwebpdemux.so.2", &webp},
	}
	for _, lib := range libs {
		if err := loadLibrary(lib.name, lib.table); err != nil {
			return err
		}
	}
	return nil
}

func signal(obj handle, name string, callback any) {
	gobject.Connect(obj, name, purego.NewCallback(callback), 0, 0, 0)
}

func goString(p *byte) string {
	n := 0
	for *(*byte)(unsafe.Add(unsafe.Pointer(p), n)) != 0 {
		n++
	}
	return string(unsafe.Slice(p, n))
}

// gError mirrors GLib's GError.
type gError struct {
	Domain  uint32
	Code    int32
	Message *byte
}

// takeError turns a GError into a Go error and frees it.
func takeError(e *gError, fallback string) error {
	if e == nil {
		return errors.New(fallback)
	}
	defer glib.FreeError(e)
	return errors.New(goString(e.Message))
}
