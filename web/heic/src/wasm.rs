use std::cell::RefCell;

thread_local! {
    static BUFFER: RefCell<Vec<u8>> = const { RefCell::new(Vec::new()) };
}

#[unsafe(no_mangle)]
pub extern "C" fn input(len: usize) -> *mut u8 {
    BUFFER.with_borrow_mut(|bytes| {
        bytes.resize(len, 0);
        bytes.as_mut_ptr()
    })
}

#[unsafe(no_mangle)]
pub extern "C" fn decode(width: u32, height: u32) -> *const u8 {
    BUFFER.with_borrow_mut(|bytes| {
        let Some(pixels) = super::decode(bytes, width, height) else {
            return std::ptr::null();
        };
        *bytes = pixels;
        bytes.as_ptr()
    })
}
