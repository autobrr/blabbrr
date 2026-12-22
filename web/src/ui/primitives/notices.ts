type Outside = CustomEvent<{ originalEvent: Event }>

export function keepUnderNotices<E extends Outside>(then?: (event: E) => void) {
  return (event: E) => {
    const { target } = event.detail.originalEvent
    if (target instanceof Element && target.closest("[data-sonner-toast]")) event.preventDefault()
    then?.(event)
  }
}
