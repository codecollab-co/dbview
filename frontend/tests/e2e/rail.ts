// The left rail in the specs. Only Explorer, AI assistant and Dashboards are always showing; every other tool sits under the
// folded "More tools" group (the folded state is the default and is saved with the workspace), so a spec asks for the button here
// and the group opens first when it has to.
import type { Locator, Page } from '@playwright/test'

export const rail = (page: Page): Locator => page.getByRole('navigation', { name: 'Main' })

/** The rail button with this name (an exact name, or a pattern). Opens "More tools" when the button is not showing. */
export async function railButton(page: Page, name: string | RegExp): Promise<Locator> {
  const nav = rail(page)
  const button = nav.getByRole('button', typeof name === 'string' ? { name, exact: true } : { name }).first()
  if (!(await button.isVisible())) {
    const toggle = nav.getByRole('button', { name: /^More tools/ })
    if ((await toggle.getAttribute('aria-expanded')) !== 'true') await toggle.click()
  }
  return button
}

export async function clickRail(page: Page, name: string | RegExp): Promise<void> {
  await (await railButton(page, name)).click()
}
