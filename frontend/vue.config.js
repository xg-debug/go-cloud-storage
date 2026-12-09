const path = require('path')
const { defineConfig } = require('@vue/cli-service')
const AutoImport = require('unplugin-auto-import/webpack')
const Components = require('unplugin-vue-components/webpack')
const { ElementPlusResolver } = require('unplugin-vue-components/resolvers')

module.exports = defineConfig({
  devServer: {
    proxy: {
      '/api': {
        target: process.env.VUE_APP_DEV_API_TARGET || 'http://localhost:8081',
        changeOrigin: true,
        pathRewrite: { '^/api': '' }
      }
    }
  },
  configureWebpack: {
    performance: {
      maxEntrypointSize: 300 * 1024,
      maxAssetSize: 300 * 1024
    },
    optimization: {
      runtimeChunk: 'single',
      splitChunks: {
        chunks: 'all',
        cacheGroups: {
          vue: {
            name: 'chunk-vue',
            test: /[\\/]node_modules[\\/](vue|vue-router|vuex)[\\/]/,
            priority: 40,
            reuseExistingChunk: true
          },
          elementPlus: {
            name: 'chunk-element-plus',
            test: module => module.resource &&
              /[\\/]node_modules[\\/]element-plus[\\/]/.test(module.resource) &&
              !/\.css$/.test(module.resource),
            priority: 30,
            chunks: 'async',
            maxSize: 180 * 1024,
            reuseExistingChunk: true
          },
          elementPlusIcons: {
            name: 'chunk-element-plus-icons',
            test: /[\\/]node_modules[\\/]@element-plus[\\/]icons-vue[\\/]/,
            priority: 35,
            reuseExistingChunk: true
          },
          markdown: {
            name: 'chunk-marked',
            test: /[\\/]node_modules[\\/](marked)[\\/]/,
            priority: 20,
            reuseExistingChunk: true
          },
          pdfjs: {
            name: 'chunk-pdfjs',
            test: /[\\/]node_modules[\\/]pdfjs-dist[\\/]/,
            priority: 25,
            chunks: 'async',
            reuseExistingChunk: true
          }
        }
      }
    },
    plugins: [
      AutoImport({
        resolvers: [ElementPlusResolver({ importStyle: 'css' })],
      }),
      Components({
        resolvers: [ElementPlusResolver({ importStyle: 'css' })],
      }),
    ],
  },
  chainWebpack: config => {
    if (config.plugins.has('extract-css')) {
      config.plugin('extract-css').tap(args => {
        args[0].ignoreOrder = true
        return args
      })
    }
    if (config.plugins.has('copy')) {
      config.plugin('copy').tap(args => {
        const patterns = [
          {
            from: path.resolve(__dirname, 'node_modules/pdfjs-dist/legacy/build/pdf.worker.min.js'),
            to: 'pdfjs/pdf.worker.min.js'
          },
          {
            from: path.resolve(__dirname, 'node_modules/pdfjs-dist/cmaps'),
            to: 'pdfjs/cmaps'
          }
        ]
        if (Array.isArray(args[0])) {
          args[0].push(...patterns)
        } else if (args[0] && Array.isArray(args[0].patterns)) {
          args[0].patterns.push(...patterns)
        }
        return args
      })
    }
  },
  css: {
    loaderOptions: {
      scss: {
        additionalData: `@import "~@/styles/variables.scss";`
      }
    }
  }
})
