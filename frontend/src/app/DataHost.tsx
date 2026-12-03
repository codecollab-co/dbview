import { useEffect } from 'react'
import { registerData } from '../features/data/register'
import { DdlHost } from '../features/designer/DdlHost'
import { TasksHost } from '../features/tasks/TasksHost'
import { TransferHost } from '../features/transfer/TransferHost'

/** The dialogs of the data features (plans, wizards, task center), and their registrations. One element in the shell. */
export function DataHost() {
  useEffect(() => registerData(), [])
  return <><DdlHost /><TransferHost /><TasksHost /></>
}
