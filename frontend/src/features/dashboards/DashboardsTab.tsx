import { lazy, Suspense } from 'react'
import { Skeleton } from '../../components/States'

const View = lazy(() => import('./DashboardsView'))

/** The tab body: the screens are a separate chunk, loaded the first time the tab opens. */
export function DashboardsTab() {
  return <Suspense fallback={<Skeleton rows={4} />}><View /></Suspense>
}
