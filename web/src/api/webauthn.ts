// SPDX-License-Identifier: MPL-2.0
/**
 * WebAuthn helpers. The server sends options in the WebAuthn JSON encoding
 * (binary values as base64url). Modern browsers convert them natively
 * (parseCreationOptionsFromJSON, toJSON); older ones use the fallback below.
 */

type Json = Record<string, unknown>

/** Relying party IDs must be host names: IP addresses never work. */
function isIPAddress(host: string): boolean {
  return /^\d{1,3}(\.\d{1,3}){3}$/.test(host) || host.includes(':') || host.startsWith('[')
}

export function passkeysSupported(): boolean {
  return (
    typeof window !== 'undefined' &&
    window.isSecureContext &&
    typeof window.PublicKeyCredential === 'function' &&
    !isIPAddress(window.location.hostname)
  )
}

export function fromB64url(s: string): ArrayBuffer {
  const b64 = s.replace(/-/g, '+').replace(/_/g, '/') + '==='.slice((s.length + 3) % 4)
  const bin = atob(b64)
  const out = new Uint8Array(bin.length)
  for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i)
  return out.buffer
}

export function toB64url(buf: ArrayBuffer | ArrayBufferView): string {
  const bytes = buf instanceof ArrayBuffer ? new Uint8Array(buf) : new Uint8Array(buf.buffer, buf.byteOffset, buf.byteLength)
  let bin = ''
  for (const b of bytes) bin += String.fromCharCode(b)
  return btoa(bin).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '')
}

type CredDescriptorJSON = { id: string; type: string; transports?: string[] }

function descriptors(list: unknown): PublicKeyCredentialDescriptor[] | undefined {
  if (!Array.isArray(list)) return undefined
  return (list as CredDescriptorJSON[]).map((d) => ({ ...d, id: fromB64url(d.id) }) as PublicKeyCredentialDescriptor)
}

const PKC = () => window.PublicKeyCredential as unknown as {
  parseCreationOptionsFromJSON?: (o: Json) => PublicKeyCredentialCreationOptions
  parseRequestOptionsFromJSON?: (o: Json) => PublicKeyCredentialRequestOptions
}

export function creationOptions(o: Json): PublicKeyCredentialCreationOptions {
  const native = PKC().parseCreationOptionsFromJSON
  if (native) return native(o)
  const user = o.user as Json
  return {
    ...(o as object),
    challenge: fromB64url(o.challenge as string),
    user: { ...(user as object), id: fromB64url(user.id as string) },
    excludeCredentials: descriptors(o.excludeCredentials),
  } as PublicKeyCredentialCreationOptions
}

export function requestOptions(o: Json): PublicKeyCredentialRequestOptions {
  const native = PKC().parseRequestOptionsFromJSON
  if (native) return native(o)
  return {
    ...(o as object),
    challenge: fromB64url(o.challenge as string),
    allowCredentials: descriptors(o.allowCredentials),
  } as PublicKeyCredentialRequestOptions
}

/** Serializes a credential like PublicKeyCredential.toJSON(). */
export function credentialJSON(cred: PublicKeyCredential): Json {
  const withToJSON = cred as PublicKeyCredential & { toJSON?: () => Json }
  if (typeof withToJSON.toJSON === 'function') return withToJSON.toJSON()
  const r = cred.response
  const response: Json = { clientDataJSON: toB64url(r.clientDataJSON) }
  if ('attestationObject' in r) {
    const att = r as AuthenticatorAttestationResponse
    response.attestationObject = toB64url(att.attestationObject)
    response.transports = att.getTransports?.() ?? []
  } else {
    const ass = r as AuthenticatorAssertionResponse
    response.authenticatorData = toB64url(ass.authenticatorData)
    response.signature = toB64url(ass.signature)
    if (ass.userHandle) response.userHandle = toB64url(ass.userHandle)
  }
  return {
    id: cred.id,
    rawId: toB64url(cred.rawId),
    type: cred.type,
    response,
    authenticatorAttachment: cred.authenticatorAttachment ?? undefined,
    clientExtensionResults: cred.getClientExtensionResults(),
  }
}

/** True when the user closed or cancelled the browser dialog. */
export function isCancelled(e: unknown): boolean {
  return e instanceof DOMException && (e.name === 'NotAllowedError' || e.name === 'AbortError')
}

export async function createPasskey(options: Json): Promise<Json> {
  const cred = (await navigator.credentials.create({ publicKey: creationOptions(options) })) as PublicKeyCredential | null
  if (!cred) throw new DOMException('cancelled', 'NotAllowedError')
  return credentialJSON(cred)
}

export async function getPasskey(options: Json): Promise<Json> {
  const cred = (await navigator.credentials.get({ publicKey: requestOptions(options) })) as PublicKeyCredential | null
  if (!cred) throw new DOMException('cancelled', 'NotAllowedError')
  return credentialJSON(cred)
}
