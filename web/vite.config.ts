import { defineConfig } from 'vite';
import react from '@vitejs/plugin-react';

export default defineConfig({
  base: '/cage-os-factory/',
  plugins: [react()],
  test: {
    environment: 'node',
  },
});
