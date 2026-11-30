import adapter from '@sveltejs/adapter-static';
import { sveltekit } from '@sveltejs/kit/vite';
import { defineConfig } from 'vite';

export default defineConfig({
  plugins: [sveltekit({
    adapter: adapter({
      pages: '../internal/web/dist',
      assets: '../internal/web/dist',
      fallback: 'index.html'
    }),
    // The fallback and its assets are served from the Go server's root.
    paths: { relative: false }
  })],
  server: { proxy: { '/api': 'http://localhost:8080' } }
});
