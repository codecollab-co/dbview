// One small icon per tree-menu action (DBView's own choice from the lucide set).
import { Bot, Braces, ClipboardCopy, Copy, Download, Droplets, FileCode, FolderInput, FolderPen, FolderPlus, Info, Layers, LayoutGrid, List, Palette, Pencil, Pin, PinOff, Plug, PlugZap, Plus, RefreshCw, Scissors, Sparkles, SquareTerminal, Table2, Trash2, Type, Unplug } from 'lucide-react'
import type { ComponentType } from 'react'
import type { MenuAction } from './nodeMenu'

type Icon = ComponentType<{ size?: number }>
export const MENU_ICON: Readonly<Partial<Record<MenuAction | 'show-columns', Icon>>> = {
  open: Plug, 'open-data': Table2, 'new-console': SquareTerminal, 'select-console': SquareTerminal, refresh: RefreshCw, properties: Info, ddl: FileCode,
  'copy-name': Copy, 'copy-qualified': ClipboardCopy, 'edit-connection': Pencil, duplicate: Copy, 'close-connection': Unplug, 'delete-connection': Trash2, watermark: Droplets,
  'new-connection-here': Plus, 'rename-group': FolderPen, 'delete-group': Trash2, colour: Palette, 'move-to-group': FolderInput, 'add-connection-for-db': PlugZap,
  pin: Pin, unpin: PinOff, 'copy-mcp': Bot, 'open-list': List, 'export-sql': Download, 'generate-data': Sparkles, design: LayoutGrid, 'create-table': Plus, rename: Type, 'copy-table': Copy,
  truncate: Scissors, drop: Trash2, 'create-schema': Layers, 'drop-schema': Trash2, 'drop-database': Trash2, 'new-group': FolderPlus, 'show-columns': Braces,
}
