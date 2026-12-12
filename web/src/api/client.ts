// SPDX-License-Identifier: MPL-2.0
import createClient, { type Middleware } from 'openapi-fetch'
import type { components, paths } from './schema'

type Schemas = components['schemas']
export type Problem = Schemas['Problem']
export type SystemInfo = Schemas['SystemInfo']
export type Me = Schemas['Me']
export type User = Schemas['User']
export type NavTab = Schemas['NavTab']
export type HouseholdSummary = Schemas['HouseholdSummary']
export type Household = Schemas['Household']
export type HouseholdProfile = Schemas['HouseholdProfile']
export type Member = Schemas['Member']
export type SessionInfo = Schemas['SessionInfo']
export type AuditEvent = Schemas['AuditEvent']
export type Role = Schemas['Role']
export type Allergen = Schemas['Allergen']
export type Weekday = Schemas['Weekday']
export type Deadline = Schemas['Deadline']
export type Passkey = Schemas['Passkey']
export type Invitation = Schemas['Invitation']
export type InvitationPreview = Schemas['InvitationPreview']
export type ServiceAccount = Schemas['ServiceAccount']
export type Scope = Schemas['Scope']
export type ConnectedApp = Schemas['ConnectedApp']
export type OAuthConsentRequest = Schemas['OAuthConsentRequest']
export type Identity = Schemas['Identity']
export type Device = Schemas['Device']
export type Unit = Schemas['Unit']
export type Ingredient = Schemas['Ingredient']
export type IngredientInput = Schemas['IngredientInput']
export type IngredientCategory = Schemas['IngredientCategory']
export type Recipe = Schemas['Recipe']
export type RecipeSummary = Schemas['RecipeSummary']
export type RecipeContent = Schemas['RecipeContent']
export type RecipeLine = Schemas['RecipeLine']
export type RecipeStep = Schemas['RecipeStep']
export type ApplianceSetting = Schemas['ApplianceSetting']
export type RecipeVersionInfo = Schemas['RecipeVersionInfo']
export type RecipeEstimate = Schemas['RecipeEstimate']
export type Price = Schemas['Price']
export type PriceUnit = Schemas['PriceUnit']
export type PriceInput = Schemas['PriceInput']
export type NutritionData = Schemas['NutritionData']
export type Nutrients = Schemas['Nutrients']
export type ReferencePrice = Schemas['ReferencePrice']
export type IngredientData = Schemas['IngredientData']
export type Cycle = Schemas['Cycle']
export type CycleSummary = Schemas['CycleSummary']
export type Proposal = Schemas['Proposal']
export type Vote = Schemas['Vote']
export type CookingClass = Schemas['CookingClass']
export type MealPlan = Schemas['MealPlan']
export type PlannedCooking = Schemas['PlannedCooking']
export type ShoppingList = Schemas['ShoppingList']
export type ShoppingItem = Schemas['ShoppingItem']
export type ShoppingOp = Schemas['ShoppingOp']
export type PantryItem = Schemas['PantryItem']
export type PantryUnit = Schemas['PantryUnit']
export type AIStatus = Schemas['AIStatus']
export type AIJob = Schemas['AIJob']
export type JobKind = Schemas['JobKind']
export type PushDevice = Schemas['PushDevice']
export type MyNotifications = Schemas['MyNotifications']
export type Delivery = Schemas['Delivery']
export type HouseholdNotifications = Schemas['HouseholdNotifications']
export type EventSetting = Schemas['EventSetting']
export type ProposalExplanation = Schemas['ProposalExplanation']
export type RatingTask = Schemas['RatingTask']
export type MyRatings = Schemas['MyRatings']
export type Rating = Schemas['Rating']
export type RatingSummary = Schemas['RatingSummary']
export type MyPreferences = Schemas['MyPreferences']
export type Preference = Schemas['Preference']
export type RecommendationSettings = Schemas['RecommendationSettings']
export type Diet = Schemas['Diet']
export type NutritionTarget = Schemas['NutritionTarget']
export type PlanNutrition = Schemas['PlanNutrition']
export type MacroCheck = Schemas['MacroCheck']
export type SecondFactorChallenge = Schemas['SecondFactorChallenge']
export type TOTPStatus = Schemas['TOTPStatus']
export type TOTPSetup = Schemas['TOTPSetup']
export type RecipeShare = Schemas['RecipeShare']
export type RecipeSharePreview = Schemas['RecipeSharePreview']

/** Error carrying the RFC 9457 problem returned by the server. */
export class ApiError extends Error {
  constructor(
    readonly status: number,
    readonly problem: Problem | null,
    readonly retryAfter: number | null = null,
  ) {
    super(problem?.title ?? `HTTP ${status}`)
  }

  /** Problem slug without the urn:gomnom:problem: prefix. */
  get slug(): string {
    return this.problem?.type.replace('urn:gomnom:problem:', '') ?? ''
  }

  /** Field errors keyed by JSON pointer (e.g. /profile/devices). */
  get fields(): Record<string, string> {
    const out: Record<string, string> = {}
    for (const e of this.problem?.errors ?? []) out[e.field] = e.message
    return out
  }
}

let csrfToken = ''
let onUnauthenticated: () => void = () => {}
let onSecondFactorSetupRequired: () => void = () => {}

/** Set by the session store after sign-in and on every /me load. */
export function setCsrfToken(token: string): void {
  csrfToken = token
}

/** Called when the server answers 401 to a request of a signed-in user. */
export function setUnauthenticatedHandler(fn: () => void): void {
  onUnauthenticated = fn
}

/** Called when the instance requires a second factor this account lacks (ADR 0016). */
export function setSecondFactorSetupHandler(fn: () => void): void {
  onSecondFactorSetupRequired = fn
}

const UNSAFE = new Set(['POST', 'PUT', 'PATCH', 'DELETE'])

const sessionMiddleware: Middleware = {
  onRequest({ request }) {
    if (UNSAFE.has(request.method) && csrfToken) request.headers.set('X-CSRF-Token', csrfToken)
    return request
  },
  async onResponse({ response, request }) {
    if (response.status === 401 && csrfToken && !request.url.endsWith('/auth/password-login')) {
      csrfToken = ''
      onUnauthenticated()
    }
    if (response.status === 403 && csrfToken) {
      const problem = (await response.clone().json().catch(() => null)) as Problem | null
      if (problem?.type === 'urn:gomnom:problem:second-factor-setup-required') onSecondFactorSetupRequired()
    }
    return response
  },
}

/** Typed client for the documented REST API (generated from api/openapi.yaml). */
export const api = createClient<paths>({
  // Absolute so it also resolves outside a browser document (tests).
  baseUrl: new URL('/api/v1', globalThis.location?.origin ?? 'http://localhost').href,
  credentials: 'same-origin',
  // Resolve fetch per call so tests can replace it.
  fetch: (request: Request) => globalThis.fetch(request),
  headers: { Accept: 'application/json' },
})
api.use(sessionMiddleware)

/**
 * Unwraps an openapi-fetch result: returns data or throws ApiError.
 * Network failures become ApiError with status 0.
 */
export async function call<T>(
  p: Promise<{ data?: T; error?: unknown; response: Response }>,
): Promise<T> {
  let res
  try {
    res = await p
  } catch {
    throw new ApiError(0, null)
  }
  if (res.response.ok) return res.data as T
  const retry = Number(res.response.headers.get('Retry-After'))
  throw new ApiError(res.response.status, (res.error as Problem) ?? null, Number.isFinite(retry) && retry > 0 ? retry : null)
}
