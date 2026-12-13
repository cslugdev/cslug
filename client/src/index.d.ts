import type { App } from 'vue'

export type PageData = {
  locale: string
  chain: string[]
  messages: Record<string, string>
  islands: Record<string, string>
  shared: Record<string, unknown>
  timezone?: string
}

export function pageData(): PageData
export function sharedData<T = unknown>(key: string): T | undefined
export function formatIcu(message: string, params?: Record<string, unknown>, locale?: string): string
export function mountIslands(options?: { setup?: (app: App, island: { id: string; element: HTMLElement }) => void }): void

type Translated = Partial<Record<string, string>> | string | null | undefined
type DateStyle = 'short' | 'medium' | 'long' | 'full' | Intl.DateTimeFormatOptions

export function useT(): {
  locale: string
  t: (key: string, params?: Record<string, unknown>) => string
  tr: (value: Translated) => string
  formatMoney: (amount: number | bigint | string, currency: string) => string
  formatDate: (value: Date | string, style?: DateStyle) => string
  formatDuration: (minutes: number) => string
}
export function pick(value: Translated, chain?: string[]): string
export function formatMoney(amount: number | bigint | string, currency: string, locale?: string): string
export function formatDate(value: Date | string, style?: DateStyle, locale?: string): string
export function formatDuration(minutes: number, locale?: string): string
export function send(
  url: string,
  options?: { method?: string; body?: unknown; headers?: Record<string, string> },
): Promise<{ ok: boolean; status: number; data: any; errors: Record<string, string> }>
