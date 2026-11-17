// Windows release builds must not open a console window.
#![cfg_attr(not(debug_assertions), windows_subsystem = "windows")]

fn main() {
    folder_sync_lab_desktop::run()
}
