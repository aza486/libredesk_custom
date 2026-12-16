import { defineConfig } from 'cypress'

export default defineConfig({
  allowCypressEnv: false,
  expose: {
    SMTP_HOST: process.env.CYPRESS_SMTP_HOST || '127.0.0.1',
    SMTP_PORT: process.env.CYPRESS_SMTP_PORT || '1025',
    MAILHOG_URL: process.env.CYPRESS_MAILHOG_URL || 'http://localhost:8025'
  },
  e2e: {
    specPattern: 'cypress/e2e/**/*.{cy,spec}.{js,jsx,ts,tsx}',
    baseUrl: 'http://localhost:9000'
  },
  component: {
    specPattern: [
      'src/**/__tests__/*.{cy,spec}.{js,ts,jsx,tsx}',
      'apps/main/src/**/__tests__/*.{cy,spec}.{js,ts,jsx,tsx}'
    ],
    devServer: {
      framework: 'vue',
      bundler: 'vite'
    }
  }
})
