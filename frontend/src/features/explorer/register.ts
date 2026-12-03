// What the navigation side plugs into the shared registry: the two tab views it draws. Imported once by the shell.
import { registerView } from '../../app/registry'
import { DdlView } from './DdlView'
import { ObjectListView } from './ObjectListView'
import { TableDetailView } from './TableDetailView'

registerView('ddl', DdlView)
registerView('table-detail', TableDetailView)
registerView('object-list', ObjectListView)
