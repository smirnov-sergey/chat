export function stubDialog() {
  const prototype = HTMLDialogElement.prototype
  const showModal = Object.getOwnPropertyDescriptor(prototype, 'showModal')
  const close = Object.getOwnPropertyDescriptor(prototype, 'close')

  Object.defineProperties(prototype, {
    showModal: {
      configurable: true,
      value(this: HTMLDialogElement) { this.open = true },
    },
    close: {
      configurable: true,
      value(this: HTMLDialogElement) { this.open = false },
    },
  })

  return () => {
    if (showModal) {
      Object.defineProperty(prototype, 'showModal', showModal)
    } else {
      Reflect.deleteProperty(prototype, 'showModal')
    }
    if (close) {
      Object.defineProperty(prototype, 'close', close)
    } else {
      Reflect.deleteProperty(prototype, 'close')
    }
  }
}
