import { expect, test } from '@playwright/test'

const viewport = { width: 320, height: 568 }

test.use({ viewport })

test('keeps login and registration controls in view on a short mobile screen', async ({ page }) => {
  await page.goto('/')

  const login = page.getByRole('region', { name: 'Вход', exact: true })
  const registration = page.getByRole('region', { name: 'Регистрация', exact: true })
  const createAccount = login.getByRole('button', { name: 'Создать аккаунт' })
  await expect(createAccount).toBeInViewport({ ratio: 1 })
  const loginTop = await login.evaluate((element) => element.getBoundingClientRect().top)

  await createAccount.click()
  const submit = registration.getByRole('button', { name: 'Зарегистрироваться' })
  const back = registration.getByRole('button', { name: 'Вернуться ко входу' })
  await expect(submit).toBeInViewport({ ratio: 1 })
  await expect(back).toBeInViewport({ ratio: 1 })
  const registrationTop = await registration.evaluate((element) => element.getBoundingClientRect().top)
  expect(registrationTop).toBeCloseTo(loginTop, 0)
  await expect
    .poll(() => page.evaluate(() => document.documentElement.scrollWidth))
    .toBeLessThanOrEqual(viewport.width)

  await back.click()
  await expect(login.getByRole('button', { name: 'Войти', exact: true })).toBeInViewport({ ratio: 1 })
})
