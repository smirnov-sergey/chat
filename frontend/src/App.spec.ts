import { mount } from '@vue/test-utils'
import { expect, test } from 'vitest'
import App from './App.vue'

test('renders the Chat page heading', () => {
  const wrapper = mount(App)

  expect(wrapper.get('main h1').text()).toBe('Chat')
})
