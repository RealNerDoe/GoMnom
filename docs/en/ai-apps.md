# Connect AI apps (ChatGPT, Claude, Claude Code)

GoMnom has an MCP endpoint. Through it, an AI app such as ChatGPT, Claude or Claude Code can work with your household:

- **Propose and add recipes**: the app searches your collection, suggests new dishes and adds them with ingredients from the catalog. New recipes can be proposed from the next vote on; a running vote does not change.
- **Read recipes and the ingredient catalog**, e.g. to avoid duplicates.
- **Read the meal plan and the shopping list**, e.g. to research prices for what is actually bought, and **note where to buy each item**: the list then shows the items grouped by store.
- **Maintain nutrition data and prices**: find ingredients without values, add nutrition data with its basis and source, record purchases from a receipt or set researched reference prices.
- **Work on AI jobs** (owners and admins only): recipe proposals for the vote, a better order for the meal plan, mapping free-text ingredient lines to the catalog.

The app acts **on your behalf**, in **one** household and only with the permissions you confirm when connecting, never beyond what your role allows. It can never vote, manage members or change your account. GoMnom checks everything it delivers: ingredients, allergens, dietary rules, appliances.

## Requirements

- The instance runs on HTTPS and `GOMNOM_PUBLIC_BASE_URL` is set. Then the endpoint is on automatically. Turn it off with `GOMNOM_MCP_HTTP_ENABLED=false`.
- The address is shown under gear → *Integrations* → *MCP address*, e.g. `https://meals.example.org/mcp`.
- For AI jobs, AI must be on for the household: gear → *AI* → **Use AI for this household**.

## How connecting works

1. You enter the MCP address in the app (see below).
2. The app opens GoMnom in the browser. If you are not signed in, you sign in.
3. You see which app wants to connect and where you return afterwards. You pick the household and the permissions. Permissions the app did not ask for (for example ones added in a newer GoMnom version) are listed below, unchecked; check them if the app should get them.

   ![Consent page](../images/getting-started/en/10-connect.png)

4. **Connect** takes you back to the app. From then on it works without signing in again.

Only confirm requests you just started yourself. The app chooses its name itself; the return address is what you can rely on.

## ChatGPT

1. In ChatGPT, open the settings and turn on **developer mode** under *Apps & Connectors* → *Advanced*. In team and company accounts an admin has to allow it first.
2. Create a custom MCP server or connector: name `GoMnom`, address `https://meals.example.org/mcp`, authentication **OAuth**.
3. ChatGPT opens the GoMnom consent page; afterwards GoMnom is available in the chat.

OpenAI renames these menus from time to time and decides which plans may use custom MCP servers and write through them. OpenAI's help on developer mode is authoritative. After a GoMnom update with new tools, click **Refresh** on the connector.

## Claude (web and desktop)

Settings → *Connectors* → **Add custom connector**, enter `https://meals.example.org/mcp` and connect. Signing in works as above.

## Claude Code

```bash
claude mcp add --transport http gomnom https://meals.example.org/mcp
```

Then run `/mcp` in Claude Code, pick `gomnom` and sign in; the browser opens the consent page. With `-s user` GoMnom is available in all projects; with `-s project` the address (without a token) goes into the project's `.mcp.json`.

**Without a browser**, e.g. for an agent on a server: create a service account (gear → *Integrations* → *New service account*) and send its token:

```bash
claude mcp add --transport http gomnom https://meals.example.org/mcp \
  --header "Authorization: Bearer gmn_…"
```

![New service account](../images/getting-started/en/09-service-account.png)

A service account belongs to the household, not to a person. For jobs it needs **Agent: take recipe jobs** (`jobs:claim`) and **Agent: deliver results** (`jobs:complete`); for recipes **Read recipes** and **Add recipes**; for the catalog **Maintain nutrition values** (`nutrition:write`), **Record purchases** (`prices:write`) and **Maintain reference prices** (`prices:estimate`). *Edit* on the integrations page adds or removes scopes later without a new token. The token is shown only once; it does not belong in `.mcp.json`; write `${GOMNOM_TOKEN}` there and set the token in your shell.

**Fully local** (instance without HTTPS, or endpoint turned off): the image also ships the MCP server for stdio; Claude Code then starts it as a container:

```bash
claude mcp add --env GOMNOM_MCP_TOKEN=gmn_… --transport stdio gomnom \
  -- docker run -i --rm -e GOMNOM_MCP_TOKEN nerdoe/gomnom:1.0.0-rc12 mcp --url https://meals.example.org
```

## Examples

> Suggest three vegetarian pumpkin dishes we don't have yet and add them to GoMnom.

> Turn this recipe into a GoMnom recipe: …

> Are there open GoMnom jobs? Then work on them.

For better results with Claude Code, use the skill [`skills/meal-planning/SKILL.md`](../../skills/meal-planning/SKILL.md). Copy the folder `skills/meal-planning` to `~/.claude/skills/`.

## Tools

| Tool                       | Permission        | What it does                                                                                      |
| -------------------------- | ----------------- | ------------------------------------------------------------------------------------------------- |
| `search_recipes`           | `recipes:read`    | Search the household's recipes by text and tag                                                    |
| `get_recipe`               | `recipes:read`    | One recipe with ingredients, steps, allergens and diets                                           |
| `search_ingredients`       | `recipes:read`    | Find ingredients in the catalog (German, English, synonyms)                                       |
| `add_recipe`               | `recipes:write`   | Add a new recipe; every line needs an ingredient from the catalog                                 |
| `get_mealplan`             | `calendar:read`   | The decided meal plan of a week (by week or date)                                                 |
| `get_shopping_list`        | `shopping:read`   | The shopping list of a week: what to buy, rounded to packages, pantry deducted, with prices       |
| `assign_stores`            | `shopping:write`  | Note per list item where to buy it (store, product note); can be called again, checked items stay |
| `list_ingredients`         | `recipes:read`    | Ingredients with nutrition data and prices, filtered by what is missing                           |
| `get_ingredient_data`      | `recipes:read`    | Nutrition data, observations and reference price of one ingredient                                |
| `set_ingredient_nutrition` | `nutrition:write` | Set the household's nutrition data per 100 g with basis and source                                |
| `add_price_observation`    | `prices:write`    | Record a real purchase, e.g. from a receipt                                                       |
| `set_reference_price`      | `prices:estimate` | Set a researched or estimated reference price                                                     |
| `claim_job`                | `jobs:claim`      | Take the oldest waiting AI job                                                                    |
| `get_result_schema`        | `jobs:claim`      | The schema for a job's result                                                                     |
| `heartbeat_job`            | `jobs:claim`      | Extend the time to work on a job                                                                  |
| `complete_job`             | `jobs:complete`   | Deliver the result; GoMnom checks it and reports errors to fix                                    |
| `fail_job`                 | `jobs:complete`   | Give a job back with a reason                                                                     |

An app only sees the tools it has permissions for. The catalog tools write at most 500 changes per connection and day; every change is in the activity log with the app's name. Details: [ADR 0018](adr/0018-catalog-data.md).

## Disconnect

- Everyone: *Account* → *Connected apps* → **Disconnect**.
- Owners and admins: gear → *Integrations* → *Connected apps* lists all connections of the household.

A connection also ends when the person leaves the household or deletes their account. If they lose the owner or admin role, the job tools stop working at once.

## Security

- Sign-in with OAuth 2.1 and PKCE. The app never gets your password.
- Access tokens last one hour and work only for `/mcp`, not for the rest of the API. Refresh tokens last 30 days and are replaced on every use; if an old one is used again, the connection ends.
- Return addresses must be HTTPS or on your own computer (`localhost`).
- Every connection and every change is in the activity log with person and app. Details: [ADR 0013](adr/0013-remote-mcp-endpoint.md).

## Troubleshooting

| Message                          | Cause and fix                                                                                  |
| -------------------------------- | ---------------------------------------------------------------------------------------------- |
| `404` at `/mcp`                  | Endpoint off: set `GOMNOM_PUBLIC_BASE_URL` with `https://`, check `GOMNOM_MCP_HTTP_ENABLED`.   |
| "The app could not be connected" | The app sent a return address that is not registered. Start again in the app.                  |
| "Request expired"                | Consent has to happen within ten minutes. Connect again in the app.                            |
| `claim_job` never finds anything | AI off for the household, or no job due right now.                                             |
| A tool reports `403`             | The permission is missing or the role does not allow it (jobs: owner or admin). Connect again. |
