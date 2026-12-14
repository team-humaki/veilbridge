<script setup lang="ts">
// Routing rules: a network through the VPN connection, or directly (#47),
// built to the accepted frames of design task 13.
//
// People come here twice: to send a network through the connection, and —
// more often — because something "does not open". So the state of every rule
// is the first column, and it is the router's own answer (GET /routes/status):
// the kernel is asked where a few addresses of the rule's network go. The
// panel does not reason about overlaps or about whether the connection works;
// it words what the device reports, the reason, and what to do about it.
//
// The screen leads rather than offers fields: the dialog starts with what the
// person wants, an empty screen is a path of three steps, and one field above
// the list answers "where does traffic to this address go".
//
// A rule applies at once, without the apply bar: it does not touch the
// router's own settings and cannot cut the panel off (only the traffic of the
// devices is marked, not the traffic to the router).
import { ElMessageBox } from 'element-plus'
import { computed, onMounted, onUnmounted, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import {
  ApiError,
  api,
  type RouteProbe,
  type RuleBody,
  type RulePath,
  type RuleStatus,
  type RulesStatus,
} from '@/api/client'
import VbIcon from '@/components/VbIcon.vue'
import { useLive } from '@/stores/live'

const { t, locale } = useI18n()
const { stale, lastUpdate } = useLive()

const st = ref<RulesStatus | null>(null)
const loaded = ref(false)
const loadError = ref('')

const POLL_MS = 15_000
let poll = 0

const words = (e: unknown) => (e instanceof Error ? e.message : String(e))

/** Counts the status requests: an answer that a later request has overtaken
 * (the poll racing an action's own reload) is dropped. */
let asked = 0

async function load() {
  const mine = ++asked
  try {
    const got = await api.routesStatus()
    if (mine !== asked) return
    st.value = got
    loadError.value = ''
  } catch (e) {
    if (mine === asked && !st.value) loadError.value = words(e)
  } finally {
    loaded.value = true
  }
}

onMounted(() => {
  void load()
  poll = window.setInterval(load, POLL_MS)
})
onUnmounted(() => window.clearInterval(poll))

const rules = computed<RuleStatus[]>(() => st.value?.rules ?? [])
const conn = computed(() => st.value?.connection ?? null)
const hasConn = computed(() => !!conn.value && conn.value.state !== 'none')
/** A rule "through" can be made: there is a connection, and the device can
 * route into one. */
const canThrough = computed(() => hasConn.value && !st.value?.refusal)
const connName = computed(() => conn.value?.name || t('routes.connNoName'))
/** The menu's own name of the screen connections are chosen on. */
const vpnScreen = computed(() => t('nav.nodes'))
const dataFrom = computed(() =>
  lastUpdate.value
    ? lastUpdate.value.toLocaleTimeString(locale.value, { hour: '2-digit', minute: '2-digit' })
    : '',
)
const throughRules = computed(() =>
  rules.value.filter((r) => r.kind === 'subnet' && r.target === 'tunnel'),
)

// --- the connection, in facts ---------------------------------------------

/** WireGuard drops its keys after three minutes without an answer. */
const SILENT_AFTER_SEC = 180

function ago(sec: number): string {
  if (sec < 90) return t('routes.agoSec', { n: sec })
  if (sec < 5400) return t('routes.agoMin', { n: Math.round(sec / 60) })
  return t('routes.agoHour', { n: Math.round(sec / 3600) })
}

interface ConnView {
  tag: 'success' | 'warning' | 'danger'
  icon: string
  word: string
  fact: string
}

/** Running and when the server last answered: facts, not a verdict "works". */
const connView = computed<ConnView | null>(() => {
  const c = conn.value
  if (!c || c.state === 'none') return null
  if (c.state === 'down') {
    return {
      tag: 'danger',
      icon: 'alert',
      word: t('routes.connDown'),
      fact: t('routes.connDownFact'),
    }
  }
  if (c.handshakeAgeSec < 0) {
    // With the engine's own words beside it, "never answered" would be a
    // guess: the device could not read the connection's state.
    return {
      tag: 'warning',
      icon: 'clock',
      word: t('routes.connSilent'),
      fact: c.detail ? t('routes.connNoFact') : t('routes.connNever'),
    }
  }
  if (c.handshakeAgeSec > SILENT_AFTER_SEC) {
    return {
      tag: 'warning',
      icon: 'clock',
      word: t('routes.connSilent'),
      fact: t('routes.connLast', { ago: ago(c.handshakeAgeSec) }),
    }
  }
  return {
    tag: 'success',
    icon: 'check',
    word: t('routes.connUp'),
    fact: t('routes.connHeard', { ago: ago(c.handshakeAgeSec) }),
  }
})

// --- a rule's state, in words ----------------------------------------------

type Tag = 'success' | 'primary' | 'warning' | 'danger' | 'info'
type Action = '' | 'apply' | 'vpn'

interface RowView {
  tag: Tag
  word: string
  /** One sentence: what happens to the traffic and why. */
  why: string
  /** Drawn as a warning rather than a note. */
  bad: boolean
  /** The device's own words, shown small under ours. */
  tech: string
  action: Action
}

const toWord = (target: string) => {
  if (target !== 'tunnel') return t('routes.toDirect')
  return conn.value?.name ? t('routes.toConn', { name: conn.value.name }) : t('routes.toConnNoName')
}

/** A rule named the way its row shows it: the network, where to, the note. */
function ruleRef(r: { value: string; target: string; note?: string }): string {
  const ref = t('routes.ruleTo', { value: r.value, to: toWord(r.target) })
  return r.note ? `${ref} (${t('routes.quoted', { text: r.note })})` : ref
}

function list(items: string[]): string {
  try {
    return new Intl.ListFormat(locale.value, { type: 'conjunction' }).format(items)
  } catch {
    return items.join(', ')
  }
}

/** Who goes where, for a rule whose addresses do not all go one way. */
function pathsText(paths: RulePath[]): string {
  const groups = new Map<string, { path: RulePath; addrs: string[] }>()
  for (const p of paths) {
    const key = `${p.via}|${p.rule?.value ?? ''}`
    const g = groups.get(key)
    if (g) g.addrs.push(p.address)
    else groups.set(key, { path: p, addrs: [p.address] })
  }
  const parts: string[] = []
  for (const { path, addrs } of groups.values()) {
    const a = list(addrs)
    if (path.via === 'connection')
      parts.push(t('routes.pathConn', { addrs: a, name: connName.value }))
    else if (path.via === 'blocked') {
      parts.push(
        conn.value?.state === 'down'
          ? t('routes.pathBlockedDown', { addrs: a, name: connName.value })
          : t('routes.pathBlocked', { addrs: a }),
      )
    } else if (path.rule)
      parts.push(t('routes.pathDirectRule', { addrs: a, rule: ruleRef(path.rule) }))
    else parts.push(t('routes.pathDirect', { addrs: a }))
  }
  return parts.join('; ')
}

function viewOf(r: RuleStatus): RowView {
  const v: RowView = { tag: 'info', word: '', why: '', bad: false, tech: '', action: '' }
  const paths = r.paths ?? []
  switch (r.state) {
    case 'active': {
      v.tag = 'success'
      v.word = t('routes.stateOk')
      const over = (r.overrides ?? [])
        .map((id) => rules.value.find((x) => x.id === id))
        .filter((x): x is RuleStatus => !!x)
        .map((x) => t('routes.ruleTo', { value: x.value, to: toWord(x.target) }))
      if (over.length === 1) v.why = t('routes.whyException', { rules: over[0] })
      else if (over.length) v.why = t('routes.whyExceptions', { rules: list(over) })
      return v
    }
    case 'partly': {
      // Blocked addresses, or addresses of a rule "through" that leave
      // directly with no exception behind it, are trouble; an exception the
      // person made themselves is the normal look of a wide rule.
      v.bad = paths.some(
        (p) => p.via === 'blocked' || (r.target === 'tunnel' && p.via === 'direct' && !p.rule),
      )
      v.tag = v.bad ? 'warning' : 'primary'
      v.word = t('routes.statePartly')
      v.why = pathsText(paths)
      return v
    }
    case 'blocked': {
      v.tag = 'danger'
      v.word = t('routes.stateBlocked')
      v.bad = true
      const nets = (conn.value?.networks ?? []).filter((n) => n !== '0.0.0.0/0' && n !== '::/0')
      if (r.reason === 'connectionDown') v.why = t('routes.whyDown', { name: connName.value })
      else if (r.reason === 'noConnection') {
        v.why = t('routes.whyNoConn')
        v.action = 'vpn'
      } else if (r.reason === 'outsideConnection') {
        v.why = nets.length
          ? t('routes.whyOutside', { name: connName.value, nets: list(nets) })
          : t('routes.whyOutsideNoNets', { name: connName.value })
      } else if (r.reason === 'deviceRefusal') v.why = t('routes.whyRefusal')
      else v.why = t('routes.whyBlocked')
      return v
    }
    case 'overridden': {
      v.word = t('routes.stateOverridden')
      const other = paths.find((p) => p.rule)?.rule
      if (r.reason === 'otherRule' && other)
        v.why = t('routes.whyOtherRule', { rule: ruleRef(other) })
      else if (r.reason === 'insideConnectionNetworks')
        v.why = t('routes.whyInside', { name: connName.value })
      else if (r.target === 'tunnel' && paths.length && paths.every((p) => p.via === 'direct')) {
        // A rule "through" whose traffic leaves directly: say it as it is.
        v.tag = 'danger'
        v.word = t('routes.stateLeak')
        v.why = t('routes.whyLeak')
        v.bad = true
      } else v.why = t('routes.whyElsewhere', { paths: pathsText(paths) })
      return v
    }
    case 'applying':
      v.tag = 'warning'
      v.word = t('routes.stateUnapplied')
      v.why = r.reason ? t('routes.whyUnappliedFailed') : t('routes.whyUnapplied')
      // The banner above the list already carries the last apply's error.
      v.tech = r.reason && r.reason !== applyError.value ? r.reason : ''
      v.bad = true
      v.action = 'apply'
      return v
    case 'refused':
      v.word = t('routes.stateUnknown')
      v.why = t('routes.whyRefused')
      v.tech = r.reason ?? ''
      return v
    default:
      v.word = t('routes.statePending')
      v.why = t('routes.whyDomain')
      return v
  }
}

/** Every rule's words, worked out once per status rather than per cell. */
const views = computed(() => new Map(rules.value.map((r) => [r.id, viewOf(r)])))
const view = (r: RuleStatus): RowView => views.value.get(r.id) ?? viewOf(r)

// --- what concerns every rule, said once -----------------------------------

const refusal = computed(() => st.value?.refusal ?? '')
const routingError = computed(() => st.value?.error ?? '')
const applyError = computed(() => st.value?.applyError ?? '')
const unapplied = computed(() => !!st.value?.unapplied || !!applyError.value)
const connDown = computed(() => conn.value?.state === 'down' && throughRules.value.length > 0)

// --- actions ---------------------------------------------------------------

/** 'apply', or `del:<id>`, while that action runs. */
const working = ref('')
/** The router's words when an action failed and the status does not say so. */
const actionError = ref('')
/** The action's failure when it is not the apply failure the status already
 * reports: the request's error carries the same words behind a prefix. */
const otherError = computed(() =>
  applyError.value && actionError.value.endsWith(applyError.value) ? '' : actionError.value,
)
// Once the rules are in place again (applied here or elsewhere), an earlier
// failure is history.
watch(unapplied, (now, was) => {
  if (was && !now) actionError.value = ''
})

async function applyNow() {
  working.value = 'apply'
  actionError.value = ''
  try {
    await api.applyRoutes()
  } catch (e) {
    actionError.value = words(e)
  } finally {
    await load()
    working.value = ''
  }
}

async function remove(r: RuleStatus) {
  try {
    await ElMessageBox.confirm(t('routes.confirmDelete', { value: r.value }), t('routes.delete'), {
      confirmButtonText: t('routes.delete'),
      cancelButtonText: t('routes.cancel'),
      type: 'warning',
    })
  } catch {
    return
  }
  working.value = `del:${r.id}`
  actionError.value = ''
  try {
    await api.deleteRoute(r.id)
    // A deleted rule acts until the set is applied: apply at once.
    await api.applyRoutes()
  } catch (e) {
    actionError.value = words(e)
  } finally {
    await load()
    working.value = ''
  }
}

// --- the dialog: what the person wants first --------------------------------

type Intent = 'tunnel' | 'all' | 'direct'
const WHOLE_V4 = '0.0.0.0/0'

const open = ref(false)
const saving = ref(false)
const form = reactive({ id: '', intent: 'tunnel' as Intent, value: '', note: '', target: 'tunnel' })
/** The network of the rule being edited, for the dialog's title. */
const editing = ref('')
const fieldError = ref('')
const fieldTech = ref('')
/** The router's words when saving failed for a reason the field is not to
 * blame for, or when there is no field to say it at ("the whole internet"). */
const saveError = ref('')

interface Net {
  family: 4 | 6
  bits: number
  /** The network's first address as a number; IPv4 only. */
  base: number
}

function parseV4(s: string): number | null {
  const p = s.split('.')
  if (p.length !== 4) return null
  let n = 0
  for (const part of p) {
    if (!/^\d{1,3}$/.test(part)) return null
    const x = Number(part)
    if (x > 255) return null
    n = n * 256 + x
  }
  return n
}

const maskOf = (bits: number) => (bits === 0 ? 0 : (0xffffffff << (32 - bits)) >>> 0)

/** A network or one address as the router takes it; null when it is neither.
 * The router has the last word (it refuses at the field); this only spares a
 * round trip for the obvious and gives the refusal our words. */
function parseNet(text: string): Net | 'prefix4' | 'prefix6' | null {
  const [addr = '', bitsText, extra] = text.trim().split('/')
  if (extra !== undefined || !addr) return null
  if (bitsText !== undefined && !/^\d{1,3}$/.test(bitsText)) return null
  if (addr.includes(':')) {
    if (!/^[0-9a-fA-F:.]+$/.test(addr) || addr.split('::').length > 2) return null
    const bits = bitsText === undefined ? 128 : Number(bitsText)
    return bits > 128 ? 'prefix6' : { family: 6, bits, base: 0 }
  }
  const n = parseV4(addr)
  if (n === null) return null
  const bits = bitsText === undefined ? 32 : Number(bitsText)
  return bits > 32 ? 'prefix4' : { family: 4, bits, base: (n & maskOf(bits)) >>> 0 }
}

/** The first host of a network, to check a rule by: 10.20.0.1 for
 * 10.20.0.0/16. An IPv6 network, or one of a single address, is taken as
 * written; a network that starts at zero ("the whole internet") gives
 * nothing. */
function firstHost(value: string): string {
  const n = parseNet(value)
  const addr = value.trim().split('/')[0] ?? ''
  if (typeof n !== 'object' || !n) return addr
  if (n.family === 6) return /^[0:]+$/.test(addr) ? '' : addr
  if (n.bits > 30) return addr
  // 0.0.0.x is not an address anything goes to.
  if (n.base === 0) return ''
  const x = n.base + 1
  return [x >>> 24, (x >>> 16) & 255, (x >>> 8) & 255, x & 255].join('.')
}

const typed = computed(() => parseNet(form.value))
const typedNet = computed<Net | null>(() => (typeof typed.value === 'object' ? typed.value : null))

/** Half the internet or more: the consequences are said before saving. */
const wide = computed(
  () =>
    form.target === 'tunnel' &&
    (form.intent === 'all' || (!!typedNet.value && typedNet.value.bits <= 1)),
)

/** The wide network typed is an IPv6 one: the warning names the family. */
const wide6 = computed(() => wide.value && typedNet.value?.family === 6)

/** The rule "through" a new "directly" rule carves an exception out of. */
const exceptionOf = computed<RuleStatus | null>(() => {
  const n = typedNet.value
  if (form.target !== 'direct' || !n || n.family !== 4) return null
  for (const r of throughRules.value) {
    if (r.id === form.id) continue
    const o = parseNet(r.value)
    if (typeof o !== 'object' || !o || o.family !== 4 || o.bits > n.bits) continue
    if ((n.base & maskOf(o.bits)) >>> 0 === o.base) return r
  }
  return null
})

/** Under a choice: what it is for, or why it cannot be made here. */
function intentHint(i: Intent): string {
  if (i !== 'direct' && !hasConn.value)
    return t('routes.intentNeedsConn', { screen: vpnScreen.value })
  if (i !== 'direct' && !canThrough.value) return t('routes.intentRefused')
  return t(`routes.intentHint_${i}`, { name: connName.value })
}

function clearErrors() {
  fieldError.value = ''
  fieldTech.value = ''
  saveError.value = ''
}

/** The choices behave as one radio group: arrows move between those that can
 * be made, and only the chosen one is a tab stop. */
const INTENTS: readonly Intent[] = ['tunnel', 'all', 'direct']
const canPick = (i: Intent) => i === 'direct' || canThrough.value

function pickByKey(e: KeyboardEvent) {
  const step =
    e.key === 'ArrowDown' || e.key === 'ArrowRight'
      ? 1
      : e.key === 'ArrowUp' || e.key === 'ArrowLeft'
        ? -1
        : 0
  if (!step) return
  e.preventDefault()
  const able = INTENTS.filter(canPick)
  const at = able.indexOf(form.intent)
  const next = able[(at + step + able.length) % able.length]
  if (!next) return
  pick(next)
  const group = e.currentTarget as HTMLElement | null
  group?.querySelector<HTMLElement>(`[data-intent="${next}"]`)?.focus()
}

/** The dialog does not close under a save in progress: its answer would land
 * in whatever was opened next. */
function closeDialog() {
  if (!saving.value) open.value = false
}

/** Enter in a field saves (the fields call this: a form of two fields and no
 * submit button is not sent by the browser), except when the consequences
 * are wide: that needs the button that names them. */
function submitForm() {
  if (!wide.value) void save()
}

function onEnter(e: Event) {
  // Enter that confirms an input method's composition is not a save.
  if (e instanceof KeyboardEvent && (e.isComposing || e.keyCode === 229)) return
  e.preventDefault()
  submitForm()
}

function pick(i: Intent) {
  if (!canPick(i)) return
  form.intent = i
  form.target = i === 'direct' ? 'direct' : 'tunnel'
  if (i === 'all') form.value = WHOLE_V4
  else if (form.value === WHOLE_V4) form.value = ''
  clearErrors()
}

function openDialog(r?: RuleStatus) {
  clearErrors()
  editing.value = r?.value ?? ''
  if (r) {
    Object.assign(form, {
      id: r.id,
      intent: 'tunnel',
      value: r.value,
      note: r.note ?? '',
      target: r.target,
    })
  } else {
    Object.assign(form, { id: '', value: '', note: '' })
    pick(canThrough.value ? 'tunnel' : 'direct')
  }
  open.value = true
}

async function save() {
  if (saving.value) return
  clearErrors()
  const typedText = form.value.trim()
  const net = parseNet(typedText)
  if (typeof net !== 'object' || !net) {
    if (!typedText) fieldError.value = t('routes.errEmpty')
    else if (net === 'prefix4') fieldError.value = t('routes.errPrefix4')
    else if (net === 'prefix6') fieldError.value = t('routes.errPrefix6')
    else fieldError.value = t('routes.errNotNet')
    return
  }
  // The router takes networks only: one address is a network of one.
  const value = typedText.includes('/') ? typedText : `${typedText}/${net.family === 4 ? 32 : 128}`
  const body: RuleBody = {
    kind: 'subnet',
    value,
    target: form.target === 'direct' ? 'direct' : 'tunnel',
  }
  const note = form.note.trim()
  if (note) body.note = note
  saving.value = true
  try {
    if (form.id) await api.updateRoute(form.id, body)
    else await api.addRoute(body)
  } catch (e) {
    // A refused network is said at its field, the router's words under ours;
    // anything else (the rule is gone, the router could not write it) is not
    // the field's fault, and "the whole internet" has no field to say it at.
    const atField =
      e instanceof ApiError && e.status === 400 && !(form.intent === 'all' && !form.id)
    if (atField) {
      fieldError.value = t('routes.errRefused')
      fieldTech.value = words(e)
    } else saveError.value = words(e)
    saving.value = false
    return
  }
  actionError.value = ''
  try {
    await api.applyRoutes()
  } catch (e) {
    // Saved and not applied: the screen says so above the list.
    actionError.value = words(e)
  }
  await load()
  saving.value = false
  open.value = false
}

// --- where traffic to an address goes (D-83) --------------------------------

/** What a check came back with, kept as data: its words are made when it is
 * shown, so they follow the panel's language. */
interface ProbeResult {
  probe?: RouteProbe
  /** Why there is no answer: the address or the name typed is one the router
   * does not check, the text is neither, or the router could not look. */
  fail?: 'addr' | 'name' | 'target' | 'failed'
  /** The device's own words. */
  tech: string
}

interface ProbeView {
  kind: 'success' | 'info' | 'warning' | 'error'
  text: string
  tech: string
}

const FAIL_WORDS = {
  addr: 'routes.probeBadAddr',
  name: 'routes.probeNoName',
  target: 'routes.probeBadTarget',
  failed: 'routes.probeFailed',
} as const

function probeView(res: ProbeResult): ProbeView {
  const p = res.probe
  if (!p) return { kind: 'warning', text: t(FAIL_WORDS[res.fail ?? 'failed']), tech: res.tech }
  const out: string[] = []
  if (p.target && p.target !== p.address)
    out.push(t('routes.probeName', { name: p.target, addr: p.address }))
  const rule = p.rule ? ruleRef(p.rule) : ''
  if (p.noRoute) {
    // No route at all is not "directly": nothing leaves, and no rule did it.
    out.push(t('routes.probeNoRoute', { addr: p.address }))
    return { kind: 'warning', text: out.join(' '), tech: res.tech }
  }
  if (p.via === 'blocked') {
    out.push(t('routes.probeBlocked', { addr: p.address }))
    if (rule) out.push(t('routes.probeByRule', { rule }))
    if (conn.value?.state === 'down')
      out.push(t('routes.probeBlockedDown', { name: connName.value }))
    else if (conn.value?.state === 'none') out.push(t('routes.probeBlockedNone'))
    return { kind: 'error', text: out.join(' '), tech: res.tech }
  }
  // The path the device picked against what the deciding rule asks: a rule
  // "through" whose address leaves directly is a leak and is said as one; a
  // "directly" rule cannot take an address out of the connection's own
  // networks. Neither is "the path is right".
  const leak = !!p.rule && p.via === 'direct' && p.rule.target === 'tunnel'
  const inside = !!p.rule && p.via === 'connection' && p.rule.target === 'direct'
  if (p.via === 'connection') {
    out.push(t('routes.probeConn', { addr: p.address, name: p.connection || connName.value }))
    if (!rule) out.push(t('routes.probeByConnNets'))
    else out.push(t(inside ? 'routes.probeCoveredBy' : 'routes.probeByRule', { rule }))
  } else {
    out.push(t('routes.probeDirect', { addr: p.address }))
    if (!rule) out.push(t('routes.probeNoRule'))
    else out.push(t(leak ? 'routes.probeCoveredBy' : 'routes.probeByRule', { rule }))
  }
  if (leak) out.push(t('routes.probeLeak'))
  if (inside) out.push(t('routes.probeInside'))
  if (p.egressIp) out.push(t('routes.probeEgress', { ip: p.egressIp }))
  if (!p.answered) {
    out.push(t(leak || inside ? 'routes.probeSilentPlain' : 'routes.probeSilent', { port: p.port }))
  } else if (p.latencyMs) out.push(t('routes.probeAnswered', { port: p.port, ms: p.latencyMs }))
  else out.push(t('routes.probeAnsweredNoMs', { port: p.port }))
  const kind = leak
    ? 'error'
    : !p.answered || inside
      ? 'warning'
      : p.via === 'connection'
        ? 'success'
        : 'info'
  return { kind, text: out.join(' '), tech: res.tech }
}

async function runProbe(target: string): Promise<ProbeResult> {
  const typedText = target.trim()
  try {
    const probe = await api.probeRoute(typedText)
    return { probe, tech: probe.detail ?? '' }
  } catch (e) {
    if (e instanceof ApiError && e.fields.target) {
      // The device refuses at this field for three different things: say
      // which by what was typed, and keep its own words under ours.
      const isAddr = typedText.includes(':')
        ? /^[0-9a-fA-F:.]+$/.test(typedText)
        : parseV4(typedText) !== null
      const isName = /^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)*\.?$/i.test(
        typedText,
      )
      return { fail: isAddr ? 'addr' : isName ? 'name' : 'target', tech: e.fields.target }
    }
    return { fail: 'failed', tech: words(e) }
  }
}

/** 'top', or a rule's id, while that check runs. */
const probing = ref('')
const topTarget = ref('')
const topResult = ref<ProbeResult | null>(null)
const topProbe = computed(() => (topResult.value ? probeView(topResult.value) : null))
const rowProbe = reactive<{ id: string; target: string; result: ProbeResult | null }>({
  id: '',
  target: '',
  result: null,
})
const rowProbeView = computed(() => (rowProbe.result ? probeView(rowProbe.result) : null))

async function checkTop() {
  if (!topTarget.value.trim() || probing.value) return
  probing.value = 'top'
  topResult.value = await runProbe(topTarget.value)
  probing.value = ''
}

async function checkRow(r: RuleStatus, target?: string) {
  if (probing.value) return
  // The first address the router itself looked up for the rule's state; for
  // a rule it has not looked at yet, the first host of its network. A
  // network that starts at zero has no such address worth asking about: the
  // field opens empty for the person's own.
  const addr = target ?? r.paths?.[0]?.address ?? firstHost(r.value)
  Object.assign(rowProbe, { id: r.id, target: addr, result: null })
  if (!addr.trim()) return
  probing.value = r.id
  rowProbe.result = await runProbe(addr)
  probing.value = ''
}
</script>

<template>
  <section class="vb-rr">
    <header class="vb-rr__head">
      <h1>{{ t('routes.title') }}</h1>
      <el-tag v-if="stale && dataFrom" size="small" type="info">
        {{ t('shell.dataFrom', { time: dataFrom }) }}
      </el-tag>
    </header>
    <p class="vb-rr__hint vb-rr__intro">{{ t('routes.intro') }}</p>

    <el-card v-if="!loaded" shadow="never">
      <el-skeleton :rows="4" animated />
    </el-card>

    <el-card v-else-if="!st" shadow="never">
      <el-empty :description="loadError || t('shell.offline')" />
    </el-card>

    <template v-else>
      <!-- What concerns every rule is said once, above the list. -->
      <el-alert v-if="refusal" type="error" :closable="false" show-icon :title="t('routes.bannerRefusalTitle')">
        <p class="vb-rr__alertp">{{ t('routes.bannerRefusal') }}</p>
        <p class="vb-rr__tech">{{ t('routes.deviceSays', { text: refusal }) }}</p>
      </el-alert>
      <el-alert
        v-else-if="connDown"
        type="error"
        :closable="false"
        show-icon
        :title="t('routes.bannerDownTitle', { name: connName })"
      >
        <p class="vb-rr__alertp">
          {{ t('routes.bannerDown') }}
          <router-link to="/nodes">{{ t('routes.openConn') }}</router-link>
        </p>
      </el-alert>
      <el-alert v-if="routingError" type="error" :closable="false" show-icon :title="t('routes.bannerErrorTitle')">
        <p class="vb-rr__alertp">{{ t('routes.bannerError') }}</p>
        <p class="vb-rr__tech">{{ t('routes.deviceSays', { text: routingError }) }}</p>
        <p v-if="otherError" class="vb-rr__tech">{{ t('routes.deviceSays', { text: otherError }) }}</p>
        <p v-if="applyError" class="vb-rr__tech">{{ t('routes.applyFailedSays', { text: applyError }) }}</p>
        <el-button size="small" :loading="working === 'apply'" @click="applyNow">{{ t('routes.putBack') }}</el-button>
      </el-alert>
      <el-alert
        v-else-if="unapplied"
        type="warning"
        :closable="false"
        show-icon
        :title="t('routes.bannerUnappliedTitle')"
      >
        <p class="vb-rr__alertp">{{ t('routes.bannerUnapplied') }}</p>
        <p v-if="otherError" class="vb-rr__tech">{{ t('routes.deviceSays', { text: otherError }) }}</p>
        <p v-if="applyError" class="vb-rr__tech">{{ t('routes.applyFailedSays', { text: applyError }) }}</p>
        <el-button size="small" :loading="working === 'apply'" @click="applyNow">{{ t('routes.applyAgain') }}</el-button>
      </el-alert>
      <el-alert
        v-else-if="actionError"
        type="error"
        show-icon
        :title="t('routes.bannerActionTitle')"
        @close="actionError = ''"
      >
        <p class="vb-rr__tech">{{ t('routes.deviceSays', { text: actionError }) }}</p>
      </el-alert>

      <!-- The connection every rule "through" uses, in facts. -->
      <div class="vb-rr__conn">
        <VbIcon name="node" class="vb-rr__muted" />
        <template v-if="connView">
          <span>
            {{ t('routes.connLine') }} <strong>{{ t('routes.quoted', { text: connName }) }}</strong>
          </span>
          <el-tag size="small" :type="connView.tag">
            <VbIcon :name="connView.icon" size="sm" class="vb-rr__tagico" />{{ connView.word }}
          </el-tag>
          <span class="vb-rr__cap">{{ connView.fact }}</span>
          <span class="vb-rr__spacer" />
          <router-link to="/nodes" class="vb-rr__cap">{{ t('routes.connChange', { screen: vpnScreen }) }}</router-link>
          <span v-if="conn?.detail" class="vb-rr__tech vb-rr__conntech">{{ t('routes.deviceSays', { text: conn.detail }) }}</span>
        </template>
        <template v-else>
          <span>{{ t('routes.connNone') }}</span>
          <span class="vb-rr__spacer" />
          <router-link to="/nodes" class="vb-rr__cap">{{ t('routes.connChoose', { screen: vpnScreen }) }}</router-link>
        </template>
      </div>

      <el-card shadow="never" class="vb-rr__card">
        <template #header>
          <div class="vb-rr__cardhead">
            <VbIcon name="rule" class="vb-rr__muted" />
            <strong>{{ t('routes.listTitle') }}</strong>
            <span class="vb-rr__spacer" />
            <span v-if="refusal" class="vb-rr__hint vb-rr__reason">{{ t('routes.addOffRefusal') }}</span>
            <el-button v-if="rules.length" size="small" @click="openDialog()">
              <VbIcon name="plus" size="sm" class="vb-rr__btnico" />{{ t('routes.add') }}
            </el-button>
          </div>
        </template>

        <!-- No rules: not "no data" but a path, with the next step marked. -->
        <div v-if="!rules.length" class="vb-rr__empty">
          <VbIcon :name="hasConn ? 'rule' : 'node'" size="xl" class="vb-rr__muted" />
          <strong>{{ hasConn ? t('routes.emptyTitle') : t('routes.noConnTitle') }}</strong>
          <p class="vb-rr__muted">{{ hasConn ? t('routes.emptyText') : t('routes.noConnText') }}</p>
          <ol class="vb-rr__steps">
            <li class="vb-rr__step" :class="hasConn ? 'is-done' : 'is-now'">
              <span class="vb-rr__stepn"><VbIcon v-if="hasConn" name="check" size="sm" /><template v-else>1</template></span>
              <span class="vb-rr__stepb">
                <strong>{{ t('routes.step1') }}</strong>
                <span class="vb-rr__cap">
                  {{ hasConn ? t('routes.step1Have', { name: connName }) : t('routes.step1None', { screen: vpnScreen }) }}
                </span>
                <router-link v-if="!hasConn" to="/nodes" class="vb-rr__stepact">
                  <el-button type="primary" size="small">
                    <VbIcon name="plus" size="sm" class="vb-rr__btnico" />{{ t('routes.step1Add') }}
                  </el-button>
                </router-link>
              </span>
            </li>
            <li class="vb-rr__step" :class="{ 'is-now': hasConn }">
              <span class="vb-rr__stepn">2</span>
              <span class="vb-rr__stepb">
                <strong>{{ t('routes.step2') }}</strong>
                <span class="vb-rr__cap">{{ t('routes.step2Text') }}</span>
                <el-button v-if="hasConn" type="primary" size="small" class="vb-rr__stepact" @click="openDialog()">
                  <VbIcon name="plus" size="sm" class="vb-rr__btnico" />{{ t('routes.add') }}
                </el-button>
              </span>
            </li>
            <li class="vb-rr__step">
              <span class="vb-rr__stepn">3</span>
              <span class="vb-rr__stepb">
                <strong>{{ t('routes.step3') }}</strong>
                <span class="vb-rr__cap">{{ t('routes.step3Text') }}</span>
              </span>
            </li>
          </ol>
        </div>

        <template v-else>
          <!-- "Why does it not open": one field for an address or a name. -->
          <form class="vb-rr__check" @submit.prevent="checkTop">
            <strong>{{ t('routes.checkTitle') }}</strong>
            <div class="vb-rr__probe">
              <el-input
                v-model="topTarget"
                class="vb-mono"
                :placeholder="t('routes.checkPlaceholder')"
                :aria-label="t('routes.checkAria')"
              />
              <el-button native-type="submit" :loading="probing === 'top'" :disabled="!topTarget.trim()">
                <VbIcon name="target" size="sm" class="vb-rr__btnico" />{{ t('routes.check') }}
              </el-button>
            </div>
            <el-alert v-if="topProbe" :type="topProbe.kind" :closable="false" show-icon :title="topProbe.text">
              <p v-if="topProbe.tech" class="vb-rr__tech">{{ t('routes.deviceSays', { text: topProbe.tech }) }}</p>
            </el-alert>
            <span class="vb-rr__hint">{{ topProbe ? t('routes.checkNote') : t('routes.checkHint') }}</span>
          </form>

          <div class="vb-rr__list" role="table">
            <div class="vb-rr__row vb-rr__row--th" role="row">
              <span role="columnheader">{{ t('routes.colState') }}</span>
              <span role="columnheader">{{ t('routes.colNet') }}</span>
              <span role="columnheader">{{ t('routes.colTo') }}</span>
              <span role="columnheader">{{ t('routes.colNote') }}</span>
              <span />
            </div>
            <template v-for="r in rules" :key="r.id">
              <div class="vb-rr__row" role="row">
                <span class="vb-rr__state" role="cell">
                  <el-tag size="small" :type="view(r).tag">{{ view(r).word }}</el-tag>
                </span>
                <span class="vb-rr__net" role="cell">
                  <span class="vb-mono vb-rr__dest">{{ r.value }}</span>
                  <span v-if="r.kind === 'domain'" class="vb-rr__zn">{{ t('routes.domainMark') }}</span>
                </span>
                <span class="vb-rr__to" role="cell">
                  <VbIcon :name="r.target === 'tunnel' ? 'node' : 'globe'" size="sm" class="vb-rr__muted" />
                  {{ toWord(r.target) }}
                </span>
                <span class="vb-rr__note" role="cell">
                  <strong v-if="r.note">{{ r.note }}</strong>
                  <span v-if="view(r).why" class="vb-rr__why" :class="{ 'is-bad': view(r).bad }">
                    <VbIcon name="alert" size="sm" />
                    <span>
                      {{ view(r).why }}
                      <span v-if="view(r).tech" class="vb-rr__tech">
                        {{ t('routes.deviceSays', { text: view(r).tech }) }}
                      </span>
                      <router-link v-if="view(r).action === 'vpn'" to="/nodes" class="vb-rr__act">
                        {{ t('routes.chooseConn', { screen: vpnScreen }) }}
                      </router-link>
                      <el-button
                        v-if="view(r).action === 'apply'"
                        link
                        type="primary"
                        size="small"
                        class="vb-rr__act"
                        :loading="working === 'apply'"
                        @click="applyNow"
                      >
                        {{ t('routes.applyAgain') }}
                      </el-button>
                    </span>
                  </span>
                </span>
                <span class="vb-rr__acts" role="cell">
                  <template v-if="r.kind === 'subnet'">
                    <el-button size="small" :loading="probing === r.id" @click="checkRow(r)">
                      <VbIcon name="target" size="sm" class="vb-rr__btnico" />{{ t('routes.check') }}
                    </el-button>
                    <el-button text size="small" :aria-label="t('routes.edit')" :title="t('routes.edit')" @click="openDialog(r)">
                      <VbIcon name="edit" size="sm" />
                    </el-button>
                  </template>
                  <el-button
                    text
                    size="small"
                    :aria-label="t('routes.delete')"
                    :title="t('routes.delete')"
                    :loading="working === `del:${r.id}`"
                    @click="remove(r)"
                  >
                    <VbIcon name="trash" size="sm" />
                  </el-button>
                </span>
              </div>
              <form v-if="rowProbe.id === r.id" class="vb-rr__rowprobe" @submit.prevent="checkRow(r, rowProbe.target)">
                <div class="vb-rr__probe">
                  <el-input v-model="rowProbe.target" class="vb-mono" :aria-label="t('routes.checkAria')" />
                  <el-button native-type="submit" :loading="probing === r.id" :disabled="!rowProbe.target.trim()">
                    <VbIcon name="target" size="sm" class="vb-rr__btnico" />{{ t('routes.check') }}
                  </el-button>
                </div>
                <el-alert v-if="rowProbeView" :type="rowProbeView.kind" :closable="false" show-icon :title="rowProbeView.text">
                  <p v-if="rowProbeView.tech" class="vb-rr__tech">
                    {{ t('routes.deviceSays', { text: rowProbeView.tech }) }}
                  </p>
                </el-alert>
                <span class="vb-rr__hint">{{ t('routes.checkNote') }}</span>
              </form>
            </template>
          </div>
          <p class="vb-rr__hint vb-rr__foot">{{ t('routes.foot') }}</p>
        </template>
      </el-card>
    </template>

    <el-dialog
      v-model="open"
      :title="form.id ? t('routes.dialogEdit', { value: editing }) : t('routes.dialogNew')"
      width="min(560px, calc(100vw - 24px))"
      :before-close="closeDialog"
    >
      <el-form label-position="top" @submit.prevent="submitForm">
        <!-- A new rule starts with what the person wants, not with fields. -->
        <el-form-item v-if="!form.id" :label="t('routes.intent')">
          <div class="vb-rr__pick" role="radiogroup" :aria-label="t('routes.intent')" @keydown="pickByKey">
            <button
              v-for="i in INTENTS"
              :key="i"
              type="button"
              class="vb-rr__picki"
              :class="{ 'is-on': form.intent === i }"
              role="radio"
              :data-intent="i"
              :aria-checked="form.intent === i"
              :tabindex="form.intent === i ? 0 : -1"
              :disabled="!canPick(i)"
              @click="pick(i)"
            >
              <span class="vb-rr__pickr" />
              <span class="vb-rr__pickb">
                <strong>{{ t(`routes.intent_${i}`) }}</strong>
                <span class="vb-rr__cap">
                  {{ intentHint(i) }}
                </span>
              </span>
            </button>
          </div>
        </el-form-item>
        <el-form-item v-else :label="t('routes.colTo')">
          <span class="vb-rr__to">
            <VbIcon :name="form.target === 'tunnel' ? 'node' : 'globe'" size="sm" class="vb-rr__muted" />
            {{ toWord(form.target) }}
          </span>
        </el-form-item>

        <el-form-item v-if="form.intent === 'all' && !form.id" :label="t('routes.nets')">
          <el-tag type="info" class="vb-mono">{{ form.value }}</el-tag>
          <div class="vb-rr__hint vb-rr__under">{{ t('routes.allHint') }}</div>
        </el-form-item>
        <el-form-item v-else :label="t('routes.net')" :error="fieldError">
          <el-input
            v-model="form.value"
            class="vb-mono"
            placeholder="10.20.0.0/16"
            @input="clearErrors"
            @keydown.enter="onEnter"
          />
          <div v-if="fieldTech" class="vb-rr__tech">{{ t('routes.deviceSays', { text: fieldTech }) }}</div>
          <div v-if="!fieldError" class="vb-rr__hint">
            {{ rules.length ? `${t('routes.netHint')} ${t('routes.netHintCheck')}` : t('routes.netHint') }}
          </div>
        </el-form-item>

        <el-alert
          v-if="wide"
          type="error"
          :closable="false"
          show-icon
          :title="t(wide6 ? 'routes.proofAll6Title' : 'routes.proofAllTitle', { name: connName })"
        >
          <p class="vb-rr__alertp">{{ t(wide6 ? 'routes.proofAll6' : 'routes.proofAll') }}</p>
        </el-alert>
        <el-alert
          v-else-if="form.target === 'tunnel'"
          type="info"
          :closable="false"
          show-icon
          :title="t('routes.proofDown', { name: connName })"
        />
        <el-alert
          v-else-if="exceptionOf"
          type="info"
          :closable="false"
          show-icon
          :title="t('routes.proofException', { rule: ruleRef(exceptionOf) })"
        />

        <el-form-item :label="t('routes.note')" class="vb-rr__notefield">
          <el-input v-model="form.note" maxlength="80" @keydown.enter="onEnter" />
          <div class="vb-rr__hint">{{ t('routes.noteHint') }}</div>
        </el-form-item>
        <el-alert v-if="saveError" type="error" :closable="false" show-icon :title="t('routes.errSave')">
          <p class="vb-rr__tech">{{ t('routes.deviceSays', { text: saveError }) }}</p>
        </el-alert>
      </el-form>
      <template #footer>
        <el-button :disabled="saving" @click="closeDialog">{{ t('routes.cancel') }}</el-button>
        <el-button :type="wide ? 'danger' : 'primary'" :loading="saving" @click="save">
          {{ wide ? t(wide6 ? 'routes.saveAll6' : 'routes.saveAll', { name: connName }) : t('routes.save') }}
        </el-button>
      </template>
    </el-dialog>
  </section>
</template>

<style scoped>
.vb-rr {
  display: flex;
  flex-direction: column;
  gap: 14px;
  container-type: inline-size;
}
.vb-rr__head {
  display: flex;
  gap: 12px;
  align-items: center;
  flex-wrap: wrap;
}
.vb-rr__head h1 {
  margin: 0;
  font-size: 22px;
}
.vb-rr__intro {
  margin: -6px 0 0;
}
.vb-rr__spacer {
  flex: 1 1 auto;
}
.vb-rr__muted {
  color: var(--vb-muted);
}
.vb-rr__hint {
  font-size: 12px;
  line-height: 1.45;
  color: var(--el-text-color-secondary);
}
.vb-rr__under {
  width: 100%;
}
.vb-rr__cap {
  font-size: 12px;
  line-height: 1.45;
  color: var(--vb-muted);
}
.vb-rr__tech {
  display: block;
  margin: 2px 0 0;
  font-family: var(--vb-font-mono, ui-monospace, monospace);
  font-size: 11px;
  line-height: 1.45;
  color: var(--vb-muted);
  overflow-wrap: anywhere;
}
.vb-rr__alertp {
  margin: 0 0 6px;
}
.vb-rr__btnico {
  margin-right: 6px;
}
.vb-rr__tagico {
  margin-right: 4px;
  vertical-align: -2px;
}

.vb-rr__conn {
  display: flex;
  gap: 10px;
  align-items: center;
  flex-wrap: wrap;
  padding: 12px 16px;
  border: 1px solid var(--vb-border);
  border-radius: 12px;
  background: var(--vb-surface);
}
.vb-rr__cardhead {
  display: flex;
  gap: 8px;
  align-items: center;
  flex-wrap: wrap;
}
.vb-rr__reason {
  margin: 0;
}

/* The empty screen as a path of three steps. */
.vb-rr__empty {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 8px;
  padding: 18px 12px;
  text-align: center;
}
.vb-rr__empty p {
  max-width: 560px;
  margin: 0 0 6px;
}
.vb-rr__steps {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  gap: 10px;
  width: 100%;
  max-width: 860px;
  margin: 0;
  padding: 0;
  list-style: none;
  text-align: left;
}
.vb-rr__step {
  display: flex;
  gap: 10px;
  align-items: flex-start;
  padding: 12px;
  border: 1px solid var(--vb-border);
  border-radius: 12px;
  background: var(--vb-surface-2);
}
.vb-rr__step.is-now {
  border-color: var(--el-color-primary-light-5);
  background: var(--vb-accent-soft);
}
.vb-rr__stepn {
  flex: 0 0 auto;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 24px;
  height: 24px;
  border: 1px solid var(--vb-border-strong);
  border-radius: 50%;
  background: var(--vb-surface);
  font-size: 12px;
  font-weight: 600;
  color: var(--vb-muted);
}
.vb-rr__step.is-done .vb-rr__stepn {
  border-color: var(--el-color-success-light-5);
  background: var(--el-color-success-light-9);
  color: var(--el-color-success);
}
.vb-rr__step.is-now .vb-rr__stepn {
  border-color: var(--vb-accent);
  background: var(--vb-accent);
  color: var(--vb-surface);
}
.vb-rr__stepb {
  display: flex;
  flex-direction: column;
  gap: 3px;
  min-width: 0;
}
.vb-rr__stepact {
  align-self: flex-start;
  margin-top: 6px;
}

/* The check above the list and under a row. */
.vb-rr__check {
  display: flex;
  flex-direction: column;
  gap: 8px;
  margin: -16px -16px 0;
  padding: 12px 16px 14px;
  border-bottom: 1px solid var(--el-border-color-lighter);
}
.vb-rr__probe {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  max-width: 560px;
}
.vb-rr__probe .el-input {
  flex: 1 1 200px;
  min-width: 0;
}
.vb-rr__conntech {
  flex: 1 1 100%;
}
.vb-rr__rowprobe {
  display: flex;
  flex-direction: column;
  gap: 8px;
  padding: 10px 16px 12px;
  border-bottom: 1px solid var(--el-border-color-lighter);
  background: var(--vb-surface-2);
}

/* A grid of rows, not el-table: a rule is a card by default (state on top,
   actions below) and the same markup becomes a table where this screen has
   the room. The room is the screen's, not the window's: the menu beside it
   takes its share. A browser without container queries keeps the cards. */
.vb-rr__list {
  display: flex;
  flex-direction: column;
  margin: 0 -16px;
  font-size: 13px;
}
.vb-rr__row {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  align-items: center;
  gap: 6px;
  padding: 12px 16px;
  border-bottom: 1px solid var(--el-border-color-lighter);
}
.vb-rr__row--th {
  display: none;
  font-size: 11px;
  font-weight: 600;
  letter-spacing: 0.06em;
  text-transform: uppercase;
  color: var(--vb-muted);
}
.vb-rr__net,
.vb-rr__note {
  min-width: 0;
  overflow-wrap: anywhere;
}
.vb-rr__dest {
  font-size: 14px;
  font-weight: 500;
}
.vb-rr__zn {
  margin-left: 6px;
  font-family: var(--vb-font-mono, ui-monospace, monospace);
  font-size: 11px;
  color: var(--vb-muted);
}
.vb-rr__to {
  display: inline-flex;
  gap: 6px;
  align-items: center;
  min-width: 0;
}
.vb-rr__note {
  display: flex;
  flex-direction: column;
}
.vb-rr__why {
  display: flex;
  gap: 6px;
  align-items: flex-start;
  margin-top: 4px;
  font-size: 12px;
  line-height: 1.45;
  color: var(--vb-muted);
}
.vb-rr__why.is-bad {
  color: var(--el-color-danger);
}
.vb-rr__why .vb-ico {
  flex: 0 0 auto;
  margin-top: 2px;
}
.vb-rr__act {
  display: block;
  width: fit-content;
  margin-top: 2px;
  font-size: 12px;
}
.vb-rr__acts {
  display: flex;
  gap: 4px;
  align-items: center;
  justify-content: flex-start;
}
.vb-rr__acts .el-button + .el-button {
  margin-left: 0;
}
.vb-rr__foot {
  margin: 10px 0 0;
}

/* The dialog's first step: what the person wants. */
.vb-rr__pick {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  gap: 8px;
  width: 100%;
}
.vb-rr__picki {
  display: flex;
  gap: 10px;
  align-items: flex-start;
  padding: 10px 12px;
  border: 1px solid var(--vb-border);
  border-radius: 10px;
  background: var(--vb-surface);
  color: inherit;
  font: inherit;
  line-height: 1.4;
  text-align: left;
  cursor: pointer;
}
.vb-rr__picki.is-on {
  border-color: var(--vb-accent);
  background: var(--vb-accent-soft);
}
.vb-rr__picki:disabled {
  cursor: not-allowed;
  opacity: 0.6;
}
.vb-rr__picki:focus-visible {
  outline: 2px solid var(--vb-accent);
  outline-offset: 2px;
}
.vb-rr__pickr {
  flex: 0 0 auto;
  box-sizing: border-box;
  width: 16px;
  height: 16px;
  margin-top: 2px;
  border: 1px solid var(--vb-border-strong);
  border-radius: 50%;
  background: var(--vb-surface);
}
.vb-rr__picki.is-on .vb-rr__pickr {
  border: 5px solid var(--vb-accent);
}
.vb-rr__pickb {
  display: flex;
  flex-direction: column;
  gap: 2px;
  min-width: 0;
}
.vb-rr__notefield {
  margin-top: 18px;
}

@container (min-width: 920px) {
  .vb-rr__row {
    /* Fixed widths where content varies per row: every row is its own grid. */
    grid-template-columns: 170px minmax(120px, 1fr) minmax(130px, 1fr) minmax(200px, 2fr) 190px;
    gap: 8px 14px;
    padding: 10px 16px;
  }
  .vb-rr__row--th {
    display: grid;
  }
  .vb-rr__acts {
    justify-content: flex-end;
  }
  .vb-rr__steps {
    grid-template-columns: repeat(3, minmax(0, 1fr));
  }
}
</style>
