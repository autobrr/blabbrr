use crate::{Client, Host, catalog};
use std::{
    ffi::{CStr, CString, c_char, c_void},
    path::PathBuf,
    slice,
};

#[repr(C)]
#[derive(Clone, Copy)]
pub struct BlabbrrHost {
    context: *mut c_void,
    update: extern "C" fn(*mut c_void, *const u8, usize),
    event: extern "C" fn(*mut c_void, *const u8, usize),
    picture: extern "C" fn(*mut c_void, u64, *const u8, usize),
    load_session: extern "C" fn(*mut c_void, *const c_char) -> *mut c_char,
    save_session: extern "C" fn(*mut c_void, *const c_char, *const c_char) -> bool,
}

// SAFETY: the header requires the context to outlive the client and its callbacks to be
// callable from any thread.
unsafe impl Send for BlabbrrHost {}
unsafe impl Sync for BlabbrrHost {}

impl Host for BlabbrrHost {
    fn update(&self, json: &str) {
        (self.update)(self.context, json.as_ptr(), json.len())
    }
    fn event(&self, json: &str) {
        (self.event)(self.context, json.as_ptr(), json.len())
    }
    fn picture(&self, id: u64, bytes: Option<&[u8]>) {
        match bytes {
            Some(bytes) => (self.picture)(self.context, id, bytes.as_ptr(), bytes.len()),
            None => (self.picture)(self.context, id, std::ptr::null(), 0),
        }
    }
    fn load_session(&self, api: &str) -> Option<String> {
        let api = CString::new(api).ok()?;
        let found = (self.load_session)(self.context, api.as_ptr());
        if found.is_null() {
            return None;
        }
        // SAFETY: the host returns a NUL-terminated string from `malloc` and gives it up here.
        let cookie = unsafe { CStr::from_ptr(found) }
            .to_str()
            .ok()
            .map(str::to_owned);
        unsafe { libc::free(found.cast()) };
        cookie
    }
    fn save_session(&self, api: &str, cookie: Option<&str>) -> bool {
        let Ok(api) = CString::new(api) else {
            return false;
        };
        match cookie.map(CString::new) {
            Some(Ok(cookie)) => (self.save_session)(self.context, api.as_ptr(), cookie.as_ptr()),
            Some(Err(_)) => false,
            None => (self.save_session)(self.context, api.as_ptr(), std::ptr::null()),
        }
    }
}

fn hand_over(text: String) -> *mut c_char {
    CString::new(text).map_or(std::ptr::null_mut(), CString::into_raw)
}

/// # Safety
/// `json` must point to `length` readable bytes.
unsafe fn parse(json: *const u8, length: usize) -> Option<serde_json::Value> {
    if json.is_null() {
        return None;
    }
    serde_json::from_slice(unsafe { slice::from_raw_parts(json, length) }).ok()
}

/// # Safety
/// `data_dir` must be a NUL-terminated path, and `host` must stay valid until `blabbrr_stop`.
#[unsafe(no_mangle)]
pub unsafe extern "C" fn blabbrr_start(host: BlabbrrHost, data_dir: *const c_char) -> *mut Client {
    let data = unsafe { CStr::from_ptr(data_dir) }.to_string_lossy();
    Box::into_raw(Box::new(Client::start(host, PathBuf::from(&*data))))
}

/// # Safety
/// `client` must come from `blabbrr_start`, and `json` must point to `length` readable bytes.
#[unsafe(no_mangle)]
pub unsafe extern "C" fn blabbrr_send(client: *const Client, json: *const u8, length: usize) {
    if let (Some(client), Some(command)) =
        (unsafe { client.as_ref() }, unsafe { parse(json, length) })
    {
        client.send(command)
    }
}

/// # Safety
/// `client` must come from `blabbrr_start`, and `json` must point to `length` readable bytes.
#[unsafe(no_mangle)]
pub unsafe extern "C" fn blabbrr_ask(
    client: *const Client,
    json: *const u8,
    length: usize,
) -> *mut c_char {
    let Some(client) = (unsafe { client.as_ref() }) else {
        return std::ptr::null_mut();
    };
    if json.is_null() {
        return std::ptr::null_mut();
    }
    let Ok(request) = std::str::from_utf8(unsafe { slice::from_raw_parts(json, length) }) else {
        return std::ptr::null_mut();
    };
    hand_over(client.ask_raw(request.to_owned()))
}

#[unsafe(no_mangle)]
pub extern "C" fn blabbrr_catalog() -> *mut c_char {
    hand_over(catalog())
}

/// # Safety
/// `text` must come from `blabbrr_ask` or `blabbrr_catalog` and not have been released.
#[unsafe(no_mangle)]
pub unsafe extern "C" fn blabbrr_release(text: *mut c_char) {
    if !text.is_null() {
        drop(unsafe { CString::from_raw(text) });
    }
}

/// # Safety
/// `client` must come from `blabbrr_start` and not have been stopped, and the call must not come
/// from inside a host callback, because it waits for running callbacks to return.
#[unsafe(no_mangle)]
pub unsafe extern "C" fn blabbrr_stop(client: *mut Client) {
    if !client.is_null() {
        drop(unsafe { Box::from_raw(client) });
    }
}
