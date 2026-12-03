/// <reference types="vite/client" />

// hls.js ships no types for its light build: the same API as the full one
declare module 'hls.js/light' {
  import Hls from 'hls.js'
  export default Hls
}
