const sizeFormatter = new Intl.NumberFormat('ru-RU', { maximumFractionDigits: 1 })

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
