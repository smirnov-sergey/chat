const sizeFormatter = new Intl.NumberFormat('ru-RU', { maximumFractionDigits: 1 })

const fileMimeTypes = new Map([
  ['.jpg', 'image/jpeg'],
  ['.jpeg', 'image/jpeg'],
  ['.png', 'image/png'],
  ['.pdf', 'application/pdf'],
])

export const acceptedMessageFileExtensions = [...fileMimeTypes.keys()].join(',')

export function getMessageFileMimeType(filename: string): string | undefined {
  const extension = filename.slice(filename.lastIndexOf('.')).toLowerCase()
  return fileMimeTypes.get(extension)
}

export function getMessageFileLabel(mimeType: string): string | undefined {
  switch (mimeType) {
    case 'image/jpeg':
    case 'image/png':
      return 'Фото'
    case 'application/pdf':
      return 'PDF'
  }
}

export function formatMessageFileSize(bytes: number): string {
  const units = ['Б', 'КиБ', 'МиБ', 'ГиБ']
  let value = bytes
  let unitIndex = 0
  while (value >= 1024 && unitIndex < units.length - 1) {
    value /= 1024
    unitIndex += 1
  }
  return `${sizeFormatter.format(value)} ${units[unitIndex]}`
}
