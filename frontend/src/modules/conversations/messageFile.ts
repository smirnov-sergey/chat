const sizeFormatter = new Intl.NumberFormat('ru-RU', { maximumFractionDigits: 1 })
const docxMimeType = 'application/vnd.openxmlformats-officedocument.wordprocessingml.document'

const fileMimeTypes = new Map([
  ['.jpg', 'image/jpeg'],
  ['.jpeg', 'image/jpeg'],
  ['.png', 'image/png'],
  ['.pdf', 'application/pdf'],
  ['.docx', docxMimeType],
])

const documentLabels = new Map([
  ['application/pdf', 'PDF'],
  [docxMimeType, 'DOCX'],
])

export const acceptedMessageFileExtensions = [...fileMimeTypes.keys()].join(',')

export function getMessageFileMimeType(filename: string): string | undefined {
  const extension = filename.slice(filename.lastIndexOf('.')).toLowerCase()
  return fileMimeTypes.get(extension)
}

export function isMessageImage(mimeType: string | undefined): boolean {
  return mimeType === 'image/jpeg' || mimeType === 'image/png'
}

export function getMessageFileLabel(mimeType: string): string | undefined {
  return isMessageImage(mimeType) ? 'Фото' : documentLabels.get(mimeType)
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
