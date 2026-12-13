import type { Plugin } from 'vite'

export function cslug(options?: { entry?: string; islands?: string[]; publicDir?: string }): Plugin
export function findIslands(root: string, dirs: string[]): string[]
