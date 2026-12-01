package browser

import (
	"encoding/json"
	"fmt"
	"strings"
)

// BuildObserverInitScript returns a lightweight read-only telemetry script injected before page JS.
// It passively records which fingerprint APIs and storage keys the target page accesses.
func BuildObserverInitScript() string {
	return `(function(){
  if (window.__gpTelemetry) return;
  let state = null;
  try {
    if (window.top && window.top !== window && typeof window.top.__gpTelemetry === 'function' && window.top.__gpTelemetry._s) {
      state = window.top.__gpTelemetry._s;
    }
  } catch (_) {}
  if (!state) {
    state = {
      api_calls: Object.create(null),
      storage_keys_read: Object.create(null),
      storage_keys_written: Object.create(null),
      anti_debug_detected: false
    };
  }
  const bump = (name) => { state.api_calls[name] = (state.api_calls[name] || 0) + 1; };

  try {
    const origToDataURL = HTMLCanvasElement.prototype.toDataURL;
    HTMLCanvasElement.prototype.toDataURL = ({
      toDataURL() {
        bump('canvas_toDataURL');
        return origToDataURL.apply(this, arguments);
      }
    }).toDataURL;
  } catch (_) {}

  try {
    if (HTMLCanvasElement.prototype.toBlob) {
      const origToBlob = HTMLCanvasElement.prototype.toBlob;
      HTMLCanvasElement.prototype.toBlob = ({
        toBlob() {
          bump('canvas_toBlob');
          return origToBlob.apply(this, arguments);
        }
      }).toBlob;
    }
  } catch (_) {}

  try {
    const origGetImageData = CanvasRenderingContext2D.prototype.getImageData;
    CanvasRenderingContext2D.prototype.getImageData = ({
      getImageData() {
        bump('canvas_getImageData');
        return origGetImageData.apply(this, arguments);
      }
    }).getImageData;
  } catch (_) {}

  for (const ctorName of ['WebGLRenderingContext', 'WebGL2RenderingContext']) {
    try {
      const ctor = window[ctorName];
      if (ctor && ctor.prototype && ctor.prototype.getParameter) {
        const origGetParam = ctor.prototype.getParameter;
        ctor.prototype.getParameter = ({
          getParameter(param) {
            if (param === 37445 || param === 37446) bump('webgl_unmasked_renderer');
            else bump('webgl_getParameter');
            return origGetParam.apply(this, arguments);
          }
        }).getParameter;
      }
    } catch (_) {}
  }

  try {
    if (window.AudioBuffer && AudioBuffer.prototype.getChannelData) {
      const origAudio = AudioBuffer.prototype.getChannelData;
      AudioBuffer.prototype.getChannelData = ({
        getChannelData() {
          bump('audio_getChannelData');
          return origAudio.apply(this, arguments);
        }
      }).getChannelData;
    }
  } catch (_) {}

  for (const prop of ['webdriver', 'hardwareConcurrency', 'deviceMemory', 'plugins', 'platform', 'languages']) {
    try {
      const proto = Object.getPrototypeOf(navigator);
      const desc = Object.getOwnPropertyDescriptor(proto, prop);
      if (desc && typeof desc.get === 'function') {
        const origGet = desc.get;
        Object.defineProperty(proto, prop, {
          configurable: true,
          enumerable: desc.enumerable,
          get: ({
            get() {
              bump('navigator_' + prop);
              return origGet.call(this);
            }
          }).get
        });
      }
    } catch (_) {}
  }

  try {
    const origLSGet = Storage.prototype.getItem;
    Storage.prototype.getItem = ({
      getItem(key) {
        try { state.storage_keys_read[String(key)] = true; } catch (_) {}
        return origLSGet.apply(this, arguments);
      }
    }).getItem;
    const origLSSet = Storage.prototype.setItem;
    Storage.prototype.setItem = ({
      setItem(key, val) {
        try { state.storage_keys_written[String(key)] = true; } catch (_) {}
        return origLSSet.apply(this, arguments);
      }
    }).setItem;
  } catch (_) {}

  try {
    const origFnCtor = Function.prototype.constructor;
    const checkDebugStr = (args) => {
      for (let i = 0; i < args.length; i++) {
        if (typeof args[i] === 'string' && args[i].indexOf('debugger') !== -1) {
          bump('debugger_constructor');
          state.anti_debug_detected = true;
        }
      }
    };
    window.Function = new Proxy(origFnCtor, {
      apply(target, thisArg, args) { checkDebugStr(args); return Reflect.apply(target, thisArg, args); },
      construct(target, args, newTarget) { checkDebugStr(args); return Reflect.construct(target, args, newTarget); }
    });
  } catch (_) {}

  const telemetryFn = () => ({
    api_calls: state.api_calls,
    storage_keys_read: Object.keys(state.storage_keys_read),
    storage_keys_written: Object.keys(state.storage_keys_written),
    anti_debug_detected: state.anti_debug_detected
  });
  Object.defineProperty(telemetryFn, '_s', {
    configurable: false,
    enumerable: false,
    writable: false,
    value: state
  });
  Object.defineProperty(window, '__gpTelemetry', {
    configurable: false,
    enumerable: false,
    writable: false,
    value: telemetryFn
  });
})();`
}

// BuildStealthInitScript generates the L1 environment & fingerprint spoofing JS according to ResolvedProfile.
// Note: it runs after BuildObserverInitScript so observer still sees page JS calls,
// and applies only the switches enabled in p (supporting strict A/B testing).
func BuildStealthInitScript(p ResolvedProfile) string {
	cfgJSON, _ := json.Marshal(map[string]any{
		"hide_automation": p.HideAutomation,
		"anti_debug":      p.AntiDebug,
		"canvas_mode":     p.CanvasMode,
		"webgl_mode":      p.WebGLMode,
		"audio_mode":      p.AudioMode,
		"fp_seed":         p.FPSeed,
		"platform":        p.Platform,
		"ua_platform":     p.UAPlatform,
		"mobile":          p.Mobile,
		"cpu_cores":       p.CPUCores,
		"device_memory":   p.DeviceMemory,
		"viewport_width":  p.ViewportWidth,
		"viewport_height": p.ViewportHeight,
		"locale":          p.Locale,
		"webgl_vendor":    p.WebGLVendor,
		"webgl_renderer":  p.WebGLRenderer,
	})

	var b strings.Builder
	fmt.Fprintf(&b, "(function(){\n  const cfg = %s;\n", string(cfgJSON))
	b.WriteString(`
  function hashSeed(str) {
    let h = 2166136261 >>> 0;
    for (let i = 0; i < str.length; i++) {
      h ^= str.charCodeAt(i);
      h = Math.imul(h, 16777619);
    }
    return h >>> 0;
  }
  function makePRNG(seedStr) {
    let a = hashSeed(seedStr || 'gp');
    return function() {
      a |= 0; a = (a + 0x6D2B79F5) | 0;
      let t = Math.imul(a ^ (a >>> 15), 1 | a);
      t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
      return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
    };
  }

  const nativeToString = Function.prototype.toString;
  const maskedFns = new WeakMap();
  function maskAsNative(fn, name) {
    const label = name || fn.name || '';
    try { Object.defineProperty(fn, 'name', { value: label, configurable: true }); } catch (_) {}
    maskedFns.set(fn, 'function ' + label + '() { [native code] }');
    return fn;
  }
  try {
    Function.prototype.toString = maskAsNative(({
      toString() {
        if (maskedFns.has(this)) return maskedFns.get(this);
        return nativeToString.apply(this, arguments);
      }
    }).toString, 'toString');
  } catch (_) {}

  const navProto = Object.getPrototypeOf(navigator);
  function defineNavGetter(prop, getterFn) {
    try {
      const prevDesc = Object.getOwnPropertyDescriptor(navProto, prop);
      const prevGet = prevDesc && typeof prevDesc.get === 'function' ? prevDesc.get : null;
      try { delete navigator[prop]; } catch (_) {}
      Object.defineProperty(navProto, prop, {
        configurable: true,
        enumerable: prevDesc ? prevDesc.enumerable : true,
        get: maskAsNative(({
          get() {
            if (prevGet) {
              try { prevGet.call(this); } catch (_) {}
            }
            return getterFn.call(this);
          }
        }).get, 'get ' + prop)
      });
    } catch (_) {}
  }

  let resolvedLangs = ['en-US', 'en'];
  if (cfg.hide_automation) {
    defineNavGetter('webdriver', () => false);
    defineNavGetter('pdfViewerEnabled', () => true);

    try {
      if (!window.chrome) {
        Object.defineProperty(window, 'chrome', {
          configurable: true,
          enumerable: true,
          writable: true,
          value: {}
        });
      }
      if (!window.chrome.app) {
        window.chrome.app = {
          InstallState: { DISABLED: 'disabled', INSTALLED: 'installed', NOT_INSTALLED: 'not_installed' },
          RunningState: { CANNOT_RUN: 'cannot_run', READY_TO_RUN: 'ready_to_run', RUNNING: 'running' },
          getDetails: maskAsNative(() => null, 'getDetails'),
          getIsInstalled: maskAsNative(() => false, 'getIsInstalled'),
          installState: maskAsNative(() => 'not_installed', 'installState'),
          isInstalled: false,
          runningState: maskAsNative(() => 'cannot_run', 'runningState')
        };
      }
      if (!window.chrome.csi) {
        window.chrome.csi = maskAsNative(() => ({
          startE: Date.now(),
          onloadT: Date.now(),
          pageT: Math.round(performance.now()),
          tran: 15
        }), 'csi');
      }
      if (!window.chrome.loadTimes) {
        window.chrome.loadTimes = maskAsNative(() => ({
          commitLoadTime: Date.now() / 1000,
          connectionInfo: 'h2',
          finishDocumentLoadTime: Date.now() / 1000,
          finishLoadTime: Date.now() / 1000,
          firstPaintAfterLoadTime: 0,
          firstPaintTime: Date.now() / 1000,
          navigationType: 'Other',
          npnNegotiatedProtocol: 'h2',
          requestTime: Date.now() / 1000,
          startLoadTime: Date.now() / 1000,
          wasAlternateProtocolAvailable: false,
          wasFetchedViaSpdy: true,
          wasNpnNegotiated: true
        }), 'loadTimes');
      }
      if (!window.chrome.runtime) {
        window.chrome.runtime = {
          OnInstalledReason: { CHROME_UPDATE: 'chrome_update', INSTALL: 'install', SHARED_MODULE_UPDATE: 'shared_module_update', UPDATE: 'update' },
          OnRestartRequiredReason: { APP_UPDATE: 'app_update', OS_UPDATE: 'os_update', PERIODIC: 'periodic' },
          PlatformArch: { ARM: 'arm', ARM64: 'arm64', MIPS: 'mips', MIPS64: 'mips64', X86_32: 'x86-32', X86_64: 'x86-64' },
          PlatformNaclArch: { ARM: 'arm', MIPS: 'mips', MIPS64: 'mips64', X86_32: 'x86-32', X86_64: 'x86-64' },
          PlatformOs: { ANDROID: 'android', CROS: 'cros', FUCHSIA: 'fuchsia', LINUX: 'linux', MAC: 'mac', OPENBSD: 'openbsd', WIN: 'win' },
          RequestUpdateCheckStatus: { NO_UPDATE: 'no_update', THROTTLED: 'throttled', UPDATE_AVAILABLE: 'update_available' },
          connect: maskAsNative(() => ({}), 'connect'),
          sendMessage: maskAsNative(() => undefined, 'sendMessage'),
          id: undefined
        };
      }
    } catch (_) {}

    try {
      const makeMimeType = (spec, plugin) => {
        const mt = Object.create(window.MimeType ? MimeType.prototype : Object.prototype);
        Object.defineProperties(mt, {
          type: { value: spec.type, enumerable: true },
          suffixes: { value: spec.suffixes, enumerable: true },
          description: { value: spec.description, enumerable: true },
          enabledPlugin: { value: plugin, enumerable: true }
        });
        return mt;
      };
      const makePlugin = (name, filename, description) => {
        const pl = Object.create(window.Plugin ? Plugin.prototype : Object.prototype);
        const mimes = [
          makeMimeType({ type: 'application/pdf', suffixes: 'pdf', description: 'Portable Document Format' }, pl),
          makeMimeType({ type: 'text/pdf', suffixes: 'pdf', description: 'Portable Document Format' }, pl)
        ];
        Object.defineProperties(pl, {
          name: { value: name, enumerable: true },
          filename: { value: filename, enumerable: true },
          description: { value: description, enumerable: true },
          length: { value: mimes.length, enumerable: true },
          0: { value: mimes[0], enumerable: true },
          1: { value: mimes[1], enumerable: true },
          'application/pdf': { value: mimes[0], enumerable: false },
          'text/pdf': { value: mimes[1], enumerable: false },
          item: { value: maskAsNative((i) => mimes[i] || null, 'item') },
          namedItem: { value: maskAsNative((n) => mimes.find((m) => m.type === n) || null, 'namedItem') },
          [Symbol.iterator]: { value: maskAsNative(() => mimes[Symbol.iterator](), 'values') }
        });
        return { pl, mimes };
      };
      const pluginSpecs = [
        ['PDF Viewer', 'internal-pdf-viewer', 'Portable Document Format'],
        ['Chrome PDF Viewer', 'internal-pdf-viewer', 'Portable Document Format'],
        ['Chromium PDF Viewer', 'internal-pdf-viewer', 'Portable Document Format'],
        ['Microsoft Edge PDF Viewer', 'internal-pdf-viewer', 'Portable Document Format'],
        ['WebKit built-in PDF', 'internal-pdf-viewer', 'Portable Document Format']
      ];
      const built = pluginSpecs.map(([n, f, d]) => makePlugin(n, f, d));
      const pluginArr = Object.create(window.PluginArray ? PluginArray.prototype : Object.prototype);
      built.forEach((b, idx) => {
        Object.defineProperty(pluginArr, idx, { value: b.pl, enumerable: true });
        Object.defineProperty(pluginArr, b.pl.name, { value: b.pl, enumerable: false });
      });
      Object.defineProperties(pluginArr, {
        length: { value: built.length, enumerable: true },
        item: { value: maskAsNative((i) => (built[i] ? built[i].pl : null), 'item') },
        namedItem: { value: maskAsNative((n) => { const f = built.find((b) => b.pl.name === n); return f ? f.pl : null; }, 'namedItem') },
        refresh: { value: maskAsNative(() => undefined, 'refresh') },
        [Symbol.iterator]: { value: maskAsNative(() => built.map((b) => b.pl)[Symbol.iterator](), 'values') }
      });

      const mimeArr = Object.create(window.MimeTypeArray ? MimeTypeArray.prototype : Object.prototype);
      const topMimes = built[0].mimes;
      topMimes.forEach((m, idx) => {
        Object.defineProperty(mimeArr, idx, { value: m, enumerable: true });
        Object.defineProperty(mimeArr, m.type, { value: m, enumerable: false });
      });
      Object.defineProperties(mimeArr, {
        length: { value: topMimes.length, enumerable: true },
        item: { value: maskAsNative((i) => topMimes[i] || null, 'item') },
        namedItem: { value: maskAsNative((n) => topMimes.find((m) => m.type === n) || null, 'namedItem') },
        [Symbol.iterator]: { value: maskAsNative(() => topMimes[Symbol.iterator](), 'values') }
      });

      defineNavGetter('plugins', () => pluginArr);
      defineNavGetter('mimeTypes', () => mimeArr);
    } catch (_) {}

    try {
      const loc = (cfg.locale || 'en-US').trim();
      const base = loc.split('-')[0];
      const langs = [];
      if (loc) langs.push(loc);
      if (base && langs.indexOf(base) === -1) langs.push(base);
      if (langs.indexOf('en-US') === -1) langs.push('en-US');
      if (langs.indexOf('en') === -1) langs.push('en');
      resolvedLangs = langs;
      const frozenLangs = Object.freeze(langs);
      defineNavGetter('languages', () => frozenLangs);
      defineNavGetter('language', () => frozenLangs[0]);
    } catch (_) {}

    try {
      if (!cfg.mobile && typeof window.matchMedia === 'function') {
        const origMatchMedia = window.matchMedia;
        window.matchMedia = maskAsNative(({
          matchMedia(query) {
            const mql = origMatchMedia.apply(this, arguments);
            const q = String(query || '').replace(/\s+/g, ' ').trim().toLowerCase();
            let forced = null;
            if (q === '(any-pointer: none)' || q === '(pointer: none)') forced = false;
            else if (q === '(any-pointer: fine)' || q === '(pointer: fine)' || q === '(any-hover: hover)' || q === '(hover: hover)') forced = true;
            if (forced === null) return mql;
            return new Proxy(mql, {
              get(target, prop, receiver) {
                if (prop === 'matches') return forced;
                const val = Reflect.get(target, prop, target);
                return typeof val === 'function' ? val.bind(target) : val;
              }
            });
          }
        }).matchMedia, 'matchMedia');
      }
    } catch (_) {}

    try {
      if (typeof window.Worker === 'function') {
        const OrigWorker = window.Worker;
        const workerShim = '(function(){try{const p=Object.getPrototypeOf(navigator);const d=(k,v)=>{try{Object.defineProperty(p,k,{configurable:true,enumerable:true,get:({get(){return v;}}).get});}catch(_){}};if(' +
          JSON.stringify(cfg.platform || '') + ')d("platform",' + JSON.stringify(cfg.platform || '') + ');if(' +
          JSON.stringify(cfg.cpu_cores || 0) + '>0)d("hardwareConcurrency",' + JSON.stringify(cfg.cpu_cores || 0) + ');if(' +
          JSON.stringify(cfg.device_memory || 0) + '>0)d("deviceMemory",' + JSON.stringify(cfg.device_memory || 0) + ');const l=Object.freeze(' +
          JSON.stringify(resolvedLangs) + ');d("languages",l);d("language",l[0]);}catch(_){}})();\n';
        window.Worker = maskAsNative(new Proxy(OrigWorker, {
          construct(target, args, newTarget) {
            try {
              const rawUrl = args && args[0] !== undefined ? String(args[0]) : '';
              const absUrl = new URL(rawUrl, location.href).href;
              if (absUrl.startsWith('blob:')) {
                const isMod = args[1] && args[1].type === 'module';
                const loader = isMod
                  ? workerShim + 'import ' + JSON.stringify(absUrl) + ';'
                  : workerShim + 'importScripts(' + JSON.stringify(absUrl) + ');';
                const wrappedUrl = URL.createObjectURL(new Blob([loader], { type: 'application/javascript' }));
                const nextArgs = [wrappedUrl].concat(Array.prototype.slice.call(args, 1));
                return Reflect.construct(target, nextArgs, newTarget);
              }
            } catch (_) {}
            return Reflect.construct(target, args, newTarget);
          }
        }), 'Worker');
      }
    } catch (_) {}

    try {
      if (window.outerWidth === 0 && cfg.viewport_width > 0) {
        Object.defineProperty(window, 'outerWidth', { configurable: true, get: maskAsNative(() => cfg.viewport_width, 'get outerWidth') });
      }
      if (window.outerHeight === 0 && cfg.viewport_height > 0) {
        Object.defineProperty(window, 'outerHeight', { configurable: true, get: maskAsNative(() => cfg.viewport_height + 74, 'get outerHeight') });
      }
    } catch (_) {}

    try {
      if (typeof Notification !== 'undefined') {
        Object.defineProperty(Notification, 'permission', {
          configurable: true,
          enumerable: true,
          get: maskAsNative(() => 'default', 'get permission')
        });
      }
    } catch (_) {}

    try {
      if (navigator.permissions && navigator.permissions.query) {
        const permProto = Object.getPrototypeOf(navigator.permissions);
        const origQuery = permProto.query || navigator.permissions.query;
        permProto.query = maskAsNative(({
          query(params) {
            if (params && params.name === 'notifications') {
              const rawPerm = (typeof Notification !== 'undefined' && Notification.permission) ? Notification.permission : 'default';
              const mappedState = rawPerm === 'default' ? 'prompt' : rawPerm;
              const status = Object.create(window.PermissionStatus ? PermissionStatus.prototype : Object.prototype);
              Object.defineProperties(status, {
                name: { value: 'notifications', enumerable: true },
                state: { value: mappedState, enumerable: true },
                onchange: { value: null, writable: true, enumerable: true }
              });
              return Promise.resolve(status);
            }
            return origQuery.apply(this, arguments);
          }
        }).query, 'query');
      }
    } catch (_) {}
  }

  if (cfg.anti_debug) {
    try {
      const w = cfg.viewport_width || window.innerWidth || 1280;
      const h = cfg.viewport_height || window.innerHeight || 800;
      Object.defineProperty(window, 'outerWidth', { configurable: true, get: maskAsNative(() => w, 'get outerWidth') });
      Object.defineProperty(window, 'outerHeight', { configurable: true, get: maskAsNative(() => h + 74, 'get outerHeight') });
    } catch (_) {}
  }

  if (cfg.cpu_cores > 0) {
    defineNavGetter('hardwareConcurrency', () => cfg.cpu_cores);
  }

  if (cfg.device_memory > 0) {
    defineNavGetter('deviceMemory', () => cfg.device_memory);
  }

  if (cfg.platform) {
    defineNavGetter('platform', () => cfg.platform);
  }

  if (cfg.ua_platform) {
    const brands = [
      { brand: 'Not(A:Brand', version: '99' },
      { brand: 'Google Chrome', version: '133' },
      { brand: 'Chromium', version: '133' }
    ];
    const fullVersionList = [
      { brand: 'Not(A:Brand', version: '99.0.0.0' },
      { brand: 'Google Chrome', version: '133.0.0.0' },
      { brand: 'Chromium', version: '133.0.0.0' }
    ];
    const uaData = {
      brands,
      mobile: !!cfg.mobile,
      platform: cfg.ua_platform,
      toJSON: maskAsNative(() => ({ brands, mobile: !!cfg.mobile, platform: cfg.ua_platform }), 'toJSON'),
      getHighEntropyValues: maskAsNative(async () => ({
        brands,
        fullVersionList,
        mobile: !!cfg.mobile,
        platform: cfg.ua_platform,
        platformVersion: cfg.ua_platform === 'Windows' ? '15.0.0' : '14.0.0',
        architecture: cfg.mobile ? 'arm' : 'x86',
        bitness: '64',
        model: cfg.mobile ? 'Pixel 8' : '',
        uaFullVersion: '133.0.0.0'
      }), 'getHighEntropyValues')
    };
    defineNavGetter('userAgentData', () => uaData);
  }

  if (cfg.canvas_mode === 'seeded_noise' || cfg.canvas_mode === 'random_noise') {
    const perturbImageData = (imgData) => {
      const rand = cfg.canvas_mode === 'random_noise'
        ? Math.random
        : makePRNG(cfg.fp_seed + ':' + imgData.width + 'x' + imgData.height);
      const data = imgData.data;
      const step = Math.max(4, Math.floor(data.length / 64));
      for (let i = 0; i < data.length; i += step) {
        const delta = rand() > 0.5 ? 1 : -1;
        data[i] = Math.max(0, Math.min(255, data[i] + delta));
      }
      return imgData;
    };
    try {
      const origGetImageData = CanvasRenderingContext2D.prototype.getImageData;
      CanvasRenderingContext2D.prototype.getImageData = maskAsNative(({
        getImageData() {
          const img = origGetImageData.apply(this, arguments);
          return perturbImageData(img);
        }
      }).getImageData, 'getImageData');

      const origToDataURL = HTMLCanvasElement.prototype.toDataURL;
      HTMLCanvasElement.prototype.toDataURL = maskAsNative(({
        toDataURL() {
          try {
            const ctx = this.getContext('2d');
            if (ctx && this.width > 0 && this.height > 0 && this.width * this.height <= 400000) {
              const tmp = document.createElement('canvas');
              tmp.width = this.width;
              tmp.height = this.height;
              const tmpCtx = tmp.getContext('2d');
              if (tmpCtx) {
                const img = origGetImageData.call(ctx, 0, 0, this.width, this.height);
                perturbImageData(img);
                tmpCtx.putImageData(img, 0, 0);
                return origToDataURL.apply(tmp, arguments);
              }
            }
          } catch (_) {}
          return origToDataURL.apply(this, arguments);
        }
      }).toDataURL, 'toDataURL');
    } catch (_) {}
  }

  if (cfg.webgl_mode === 'spoof_gpu' && (cfg.webgl_vendor || cfg.webgl_renderer)) {
    for (const ctorName of ['WebGLRenderingContext', 'WebGL2RenderingContext']) {
      try {
        const ctor = window[ctorName];
        if (!ctor || !ctor.prototype || !ctor.prototype.getParameter) continue;
        const origGetParam = ctor.prototype.getParameter;
        ctor.prototype.getParameter = maskAsNative(({
          getParameter(param) {
            if (param === 37445 && cfg.webgl_vendor) {
              try { origGetParam.apply(this, arguments); } catch (_) {}
              return cfg.webgl_vendor;
            }
            if (param === 37446 && cfg.webgl_renderer) {
              try { origGetParam.apply(this, arguments); } catch (_) {}
              return cfg.webgl_renderer;
            }
            return origGetParam.apply(this, arguments);
          }
        }).getParameter, 'getParameter');
      } catch (_) {}
    }
  }

  if (cfg.audio_mode === 'seeded_noise') {
    try {
      if (window.AudioBuffer && AudioBuffer.prototype.getChannelData) {
        const origGetChannelData = AudioBuffer.prototype.getChannelData;
        AudioBuffer.prototype.getChannelData = maskAsNative(({
          getChannelData() {
            const ch = origGetChannelData.apply(this, arguments);
            const rand = makePRNG(cfg.fp_seed + ':audio:' + ch.length);
            for (let i = 0; i < ch.length; i += 100) {
              ch[i] = ch[i] + (rand() - 0.5) * 1e-6;
            }
            return ch;
          }
        }).getChannelData, 'getChannelData');
      }
    } catch (_) {}
  }
})();
`)
	return b.String()
}
