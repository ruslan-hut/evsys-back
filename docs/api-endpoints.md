# API Endpoints Reference

Detailed documentation for all REST API endpoints.

**Related documentation:** [API Structure Overview](api-structure.md)

---

## Table of Contents

- [Public Endpoints](#public-endpoints)
  - [GET /config/{name}](#get-apiv1configname)
  - [GET /roaming/tariffs](#get-apiv1roamingtariffs)
  - [POST /users/authenticate](#post-apiv1usersauthenticate)
  - [POST /users/register](#post-apiv1usersregister)
- [Users](#users)
  - [GET /users/info/{name}](#get-apiv1usersinfoname)
  - [GET /users/list](#get-apiv1userslist)
  - [POST /users/create](#post-apiv1userscreate)
  - [PUT /users/update/{username}](#put-apiv1usersupdateusername)
  - [DELETE /users/delete/{username}](#delete-apiv1usersdeleteusername)
- [User Tags](#user-tags)
  - [GET /user-tags/list](#get-apiv1user-tagslist)
  - [GET /user-tags/info/{idTag}](#get-apiv1user-tagsinfoidtag)
  - [POST /user-tags/create](#post-apiv1user-tagscreate)
  - [PUT /user-tags/update/{idTag}](#put-apiv1user-tagsupdateidtag)
  - [DELETE /user-tags/delete/{idTag}](#delete-apiv1user-tagsdeleteidtag)
- [Locations](#locations)
  - [GET /locations](#get-apiv1locations)
  - [GET /chp](#get-apiv1chp)
  - [GET /chp/{search}](#get-apiv1chpsearch)
  - [GET /point/{id}](#get-apiv1pointid)
  - [POST /point/{id}](#post-apiv1pointid)
  - [GET /point/{id}/password](#get-apiv1pointidpassword)
  - [PUT /point/{id}/password](#put-apiv1pointidpassword)
- [Transactions](#transactions)
  - [GET /transactions/active](#get-apiv1transactionsactive)
  - [GET /transactions/list](#get-apiv1transactionslist)
  - [GET /transactions/list/{period}](#get-apiv1transactionslistperiod)
  - [GET /transactions/recent](#get-apiv1transactionsrecent)
  - [GET /transactions/info/{id}](#get-apiv1transactionsinfoid)
- [Payments](#payments)
  - [GET /payment/methods](#get-apiv1paymentmethods)
  - [POST /payment/save](#post-apiv1paymentsave)
  - [POST /payment/update](#post-apiv1paymentupdate)
  - [POST /payment/delete](#post-apiv1paymentdelete)
  - [POST /payment/order](#post-apiv1paymentorder)
- [Reports](#reports)
  - [GET /report/month](#get-apiv1reportmonth)
  - [GET /report/user](#get-apiv1reportuser)
  - [GET /report/charger](#get-apiv1reportcharger)
  - [GET /report/uptime](#get-apiv1reportuptime)
  - [GET /report/status](#get-apiv1reportstatus)
  - [GET /report/concurrency](#get-apiv1reportconcurrency)
- [Central System](#central-system)
  - [POST /csc](#post-apiv1csc)
- [Utility](#utility)
  - [GET /log/{name}](#get-apiv1logname)
- [MCP and OAuth](#mcp-and-oauth)
- [WebSocket](#websocket)
  - [WebSocket Request](#websocket-request)
  - [WebSocket Response](#websocket-response)

---

## Public Endpoints

These endpoints do not require authentication.

### GET /api/v1/config/{name}

Retrieve configuration by name.

**Path Parameters:**

| Parameter | Type | Required | Description |
|-----------|------|----------|-------------|
| name | string | Yes | Configuration name |

**Response:**

Returns configuration data as JSON object. Structure varies based on configuration name.

**Error Response:**

```json
{
  "status_code": 2001,
  "status_message": "Failed to get config: <error>",
  "timestamp": "2024-01-15T10:30:00Z"
}
```

---

### GET /api/v1/roaming/tariffs

Prices charged to roaming partners, read from Nomadus. Shown on the public page
`/roaming-tariff` of evsys-front, which partner contracts refer to.

**Response:**

```json
[
  {
    "id": "1",
    "currency": "EUR",
    "price_per_kwh": 0.405,
    "last_updated": "2026-12-14T22:07:21Z"
  }
]
```

| Field | Type | Description |
|-------|------|-------------|
| id | string | Tariff id in Nomadus |
| currency | string | ISO 4217 code |
| price_per_kwh | number | Price in units of `currency` (not cents), **without VAT**; always above 0 |
| last_updated | string, null | When the tariff changed, RFC 3339 UTC; null if Nomadus holds no date |

The list is never empty. An answer of Nomadus is reused for 5 minutes. When
Nomadus fails, the last good answer is served, however old; an empty list or a
zero price from Nomadus counts as a failure.

**Error Responses** (no price is given; the body does not name the cause):

| Status | When |
|--------|------|
| 502 | Nomadus failed and there is no earlier answer since the start |
| 503 | Reading Nomadus is switched off (`nomadus.enabled`) or its url or token is missing |

---

### POST /api/v1/users/authenticate

Authenticate user with username/password or token.

**Request Body:**

```json
{
  "username": "user@example.com",
  "password": "password123"
}
```

Or authenticate with token only:

```json
{
  "password": "your-auth-token"
}
```

**Request Fields:**

| Field | Type | Required | Description |
|-------|------|----------|-------------|
| username | string | No | Username (email). If empty, authenticates by token. |
| password | string | Yes | Password or authentication token |

**Success Response:**

```json
{
  "username": "user@example.com",
  "name": "John Doe",
  "role": "user",
  "access_level": 1,
  "email": "user@example.com",
  "payment_plan": "standard",
  "group": "default",
  "token": "abc123...",
  "user_id": "uid123...",
  "date_registered": "2024-01-01T00:00:00Z",
  "last_seen": "2024-01-15T10:30:00Z"
}
```

**Response Fields:**

| Field | Type | Description |
|-------|------|-------------|
| username | string | User's username |
| name | string | User's display name |
| role | string | User role: `admin`, `operator`, or `user` |
| access_level | integer | Access level (0-10) |
| email | string | Email address |
| payment_plan | string | Active payment plan ID |
| group | string | User group |
| token | string | Authentication token for subsequent requests |
| user_id | string | Unique user identifier |
| date_registered | string | Registration timestamp (ISO 8601) |
| last_seen | string | Last activity timestamp (ISO 8601) |

**Error Response (401):**

```json
{
  "status_code": 2001,
  "status_message": "Not authorized: <error>",
  "timestamp": "2024-01-15T10:30:00Z"
}
```

---

### POST /api/v1/users/register

Register a new user account.

**Request Body:**

```json
{
  "username": "user@example.com",
  "password": "password123",
  "token": "INVITE",
  "name": "John Doe",
  "email": "user@example.com"
}
```

**Request Fields:**

| Field | Type | Required | Validation | Description |
|-------|------|----------|------------|-------------|
| username | string | Yes | Unique | Username |
| password | string | Yes | Required | Password |
| token | string | Yes | Valid invite code | Invite code |
| name | string | No | - | Display name |
| email | string | No | Valid email format | Email address |

Any other field (`role`, `access_level`, `payment_plan`, `group`, ...) is
ignored without an error: the server always creates a regular user with access
level 0, the default plan and the default group.

**Success Response:**

Returns the created [User](#user-object) object with generated `user_id`; `password` is empty.

**Error Response (400):**

```json
{
  "status_code": 2001,
  "status_message": "Failed to decode user data: <error>",
  "timestamp": "2024-01-15T10:30:00Z"
}
```

**Error Response (500):**

```json
{
  "status_code": 2001,
  "status_message": "Failed to save user: <error>",
  "timestamp": "2024-01-15T10:30:00Z"
}
```

---

## Users

All endpoints in this section require authentication.

### GET /api/v1/users/info/{name}

Get detailed information about a specific user.

**Path Parameters:**

| Parameter | Type | Required | Description |
|-----------|------|----------|-------------|
| name | string | Yes | Username to look up |

**Success Response:**

```json
{
  "username": "user@example.com",
  "name": "John Doe",
  "role": "user",
  "access_level": 1,
  "email": "user@example.com",
  "date_registered": "2024-01-01T00:00:00Z",
  "last_seen": "2024-01-15T10:30:00Z",
  "payment_plans": [
    {
      "plan_id": "standard",
      "description": "Standard Plan",
      "is_default": true,
      "is_active": true,
      "price_per_kwh": 35,
      "price_per_hour": 0,
      "start_time": "00:00",
      "end_time": "23:59"
    }
  ],
  "user_tags": [
    {
      "username": "user@example.com",
      "user_id": "uid123",
      "id_tag": "TAG001",
      "source": "mobile",
      "is_enabled": true,
      "local": false,
      "note": "",
      "date_registered": "2024-01-01T00:00:00Z",
      "last_seen": "2024-01-15T10:30:00Z"
    }
  ],
  "payment_methods": [
    {
      "description": "My Visa",
      "identifier": "pm_123",
      "card_number": "****1234",
      "card_type": "credit",
      "card_brand": "visa",
      "card_country": "US",
      "expiry_date": "12/25",
      "is_default": true
    }
  ]
}
```

**Response Fields (UserInfo):**

| Field | Type | Description |
|-------|------|-------------|
| username | string | Username |
| name | string | Display name |
| role | string | User role |
| access_level | integer | Access level (0-10) |
| email | string | Email address |
| date_registered | string | Registration date (ISO 8601) |
| last_seen | string | Last activity (ISO 8601) |
| payment_plans | array | Array of [PaymentPlan](#paymentplan-object) objects |
| user_tags | array | Array of [UserTag](#usertag-object) objects |
| payment_methods | array | Array of [PaymentMethod](#paymentmethod-object) objects |

---

### GET /api/v1/users/list

List all users. Results may be filtered based on the requesting user's role and access level.

**Success Response:**

Returns an array of [User](#user-object) objects.

```json
[
  {
    "username": "user1@example.com",
    "name": "User One",
    "role": "user",
    "access_level": 1,
    "email": "user1@example.com",
    "date_registered": "2024-01-01T00:00:00Z",
    "last_seen": "2024-01-15T10:30:00Z"
  }
]
```

---

### POST /api/v1/users/create

Create a new user account (admin/operator only). An operator creates regular
users only, with an access level not above their own; anything else is 403.

**Request Body:**

```json
{
  "username": "newuser@example.com",
  "password": "password123",
  "name": "New User",
  "email": "newuser@example.com",
  "role": "user",
  "access_level": 1,
  "payment_plan": "standard"
}
```

**Request Fields:**

| Field | Type | Required | Validation | Description |
|-------|------|----------|------------|-------------|
| username | string | Yes | Min 3 chars, unique | Username |
| password | string | Yes | Min 6 chars | Password |
| name | string | No | - | Display name |
| email | string | No | Valid email format | Email address |
| role | string | No | `admin`, `operator`, or empty | User role (empty = regular user) |
| access_level | integer | No | 0-10, default: 0 | Access level |
| payment_plan | string | No | - | Payment plan ID |

**Success Response (201 Created):**

```json
{
  "user_id": "abc123...",
  "username": "newuser@example.com",
  "name": "New User",
  "email": "newuser@example.com",
  "role": "user",
  "access_level": 1,
  "payment_plan": "standard",
  "date_registered": "2024-01-15T10:30:00Z"
}
```

**Error Responses:**

| Status | Description |
|--------|-------------|
| 400 | Invalid input data or username already exists |
| 403 | Not admin/operator, or an operator outside the rules above |

---

### PUT /api/v1/users/update/{username}

Update an existing user's information (admin/operator only).

An operator updates regular users only, whose access level is and stays not
above the operator's own, and cannot assign the `admin` or `operator` role. On
their own account an operator may change everything but the role and the access
level; an empty `role` or an absent `access_level` leaves them as they are.
Anything else is 403 and changes nothing.

**Path Parameters:**

| Parameter | Type | Required | Description |
|-----------|------|----------|-------------|
| username | string | Yes | Username of the user to update |

**Request Body:**

All fields are optional. An absent `role` or `access_level` is written as empty
and 0, and an absent `warning_emails_enabled` or `warning_email` as off and
empty; other absent fields are left alone.

```json
{
  "name": "Updated Name",
  "email": "updated@example.com",
  "password": "newpassword123",
  "role": "operator",
  "access_level": 5,
  "payment_plan": "premium"
}
```

**Request Fields:**

| Field | Type | Required | Validation | Description |
|-------|------|----------|------------|-------------|
| name | string | No | - | Display name |
| email | string | No | Valid email format | Email address |
| password | string | No | Min 6 chars | New password (only if changing) |
| role | string | No | `admin`, `operator`, or empty | User role |
| access_level | integer | No | 0-10 | Access level |
| payment_plan | string | No | - | Payment plan ID |

**Note:** Username cannot be changed.

**Success Response (200 OK):**

```json
{
  "user_id": "abc123...",
  "username": "user@example.com",
  "name": "Updated Name",
  "email": "updated@example.com",
  "role": "operator",
  "access_level": 5,
  "payment_plan": "premium",
  "date_registered": "2024-01-01T00:00:00Z",
  "last_seen": "2024-01-15T10:30:00Z"
}
```

**Error Responses:**

| Status | Description |
|--------|-------------|
| 400 | Invalid input data |
| 403 | Not admin/operator, or an operator outside the rules above |
| 404 | User not found |

---

### DELETE /api/v1/users/delete/{username}

Delete a user account (admin/operator only). An operator deletes regular users
only, with an access level not above their own; anything else is 403.

**Path Parameters:**

| Parameter | Type | Required | Description |
|-----------|------|----------|-------------|
| username | string | Yes | Username of the user to delete |

**Success Response (200 OK):**

```json
{
  "success": true,
  "message": "User deleted successfully"
}
```

**Error Responses:**

| Status | Description |
|--------|-------------|
| 403 | Not admin/operator, or an operator outside the rules above |
| 404 | User not found |

---

## User Tags

All user tag endpoints require authentication and admin/operator role.

### GET /api/v1/user-tags/list

List all user tags in the system.

**Success Response:**

Returns an array of [UserTag](#usertag-object) objects.

```json
[
  {
    "username": "user@example.com",
    "user_id": "uid123",
    "id_tag": "TAG001",
    "source": "manual",
    "is_enabled": true,
    "local": false,
    "note": "Main RFID card",
    "date_registered": "2024-01-01T00:00:00Z",
    "last_seen": "2024-01-15T10:30:00Z"
  }
]
```

**Error Responses:**

| Status | Description |
|--------|-------------|
| 401 | Not authenticated |
| 403 | Insufficient permissions (not admin/operator) |

---

### GET /api/v1/user-tags/info/{idTag}

Get details for a specific user tag.

**Path Parameters:**

| Parameter | Type | Required | Description |
|-----------|------|----------|-------------|
| idTag | string | Yes | The tag identifier |

**Success Response:**

Returns a [UserTag](#usertag-object) object.

```json
{
  "username": "user@example.com",
  "user_id": "uid123",
  "id_tag": "TAG001",
  "source": "manual",
  "is_enabled": true,
  "local": false,
  "note": "Main RFID card",
  "date_registered": "2024-01-01T00:00:00Z",
  "last_seen": "2024-01-15T10:30:00Z"
}
```

**Error Responses:**

| Status | Description |
|--------|-------------|
| 401 | Not authenticated |
| 403 | Insufficient permissions (not admin/operator) |
| 404 | Tag not found |

---

### POST /api/v1/user-tags/create

Create a new user tag.

**Request Body:**

```json
{
  "username": "user@example.com",
  "user_id": "uid123",
  "id_tag": "TAG002",
  "source": "manual",
  "is_enabled": true,
  "local": false,
  "note": "Secondary card"
}
```

**Request Fields:**

| Field | Type | Required | Description |
|-------|------|----------|-------------|
| username | string | Yes | Associated username |
| user_id | string | No | User ID (auto-populated from username if not provided) |
| id_tag | string | Yes | Unique tag identifier (e.g., RFID number) |
| source | string | No | Tag source/origin |
| is_enabled | boolean | No | Whether tag is active (default: true) |
| local | boolean | No | Local flag (default: false) |
| note | string | No | Administrative notes |

**Success Response (201 Created):**

Returns the created [UserTag](#usertag-object) object.

**Error Responses:**

| Status | Description |
|--------|-------------|
| 400 | Invalid input data or id_tag already exists |
| 401 | Not authenticated |
| 403 | Insufficient permissions (not admin/operator) |
| 404 | Username not found |

---

### PUT /api/v1/user-tags/update/{idTag}

Update an existing user tag.

**Path Parameters:**

| Parameter | Type | Required | Description |
|-----------|------|----------|-------------|
| idTag | string | Yes | The tag identifier to update |

**Request Body:**

All fields are optional. Only provided fields will be updated.

```json
{
  "username": "newuser@example.com",
  "source": "rfid",
  "is_enabled": false,
  "local": true,
  "note": "Updated note"
}
```

**Request Fields:**

| Field | Type | Required | Description |
|-------|------|----------|-------------|
| username | string | No | Change associated user |
| source | string | No | Tag source/origin |
| is_enabled | boolean | No | Whether tag is active |
| local | boolean | No | Local flag |
| note | string | No | Administrative notes |

**Note:** The `id_tag` cannot be changed after creation.

**Success Response (200 OK):**

Returns the updated [UserTag](#usertag-object) object.

**Error Responses:**

| Status | Description |
|--------|-------------|
| 400 | Invalid input data |
| 401 | Not authenticated |
| 403 | Insufficient permissions (not admin/operator) |
| 404 | Tag not found or username not found |

---

### DELETE /api/v1/user-tags/delete/{idTag}

Delete a user tag.

**Path Parameters:**

| Parameter | Type | Required | Description |
|-----------|------|----------|-------------|
| idTag | string | Yes | The tag identifier to delete |

**Success Response (200 OK):**

```json
{
  "success": true,
  "message": "Tag deleted successfully"
}
```

**Error Responses:**

| Status | Description |
|--------|-------------|
| 401 | Not authenticated |
| 403 | Insufficient permissions (not admin/operator) |
| 404 | Tag not found |

---

## Locations

### GET /api/v1/locations

List all locations accessible to the authenticated user.

**Success Response:**

Returns an array of [Location](#location-object) objects.

```json
[
  {
    "id": "LOC001",
    "roaming": false,
    "name": "Main Station",
    "address": "123 Main St",
    "city": "New York",
    "postal_code": "10001",
    "country": "USA",
    "coordinates": {
      "latitude": 40.7128,
      "longitude": -74.0060
    },
    "power_limit": 150000,
    "default_power_limit": 50000,
    "charge_points": [...]
  }
]
```

---

### GET /api/v1/chp

List all charge points accessible to the authenticated user.

**Success Response:**

Returns an array of [ChargePoint](#chargepoint-object) objects.

---

### GET /api/v1/chp/{search}

Search charge points by ID or other criteria.

**Path Parameters:**

| Parameter | Type | Required | Description |
|-----------|------|----------|-------------|
| search | string | Yes | Search query (charge point ID, title, etc.) |

**Success Response:**

Returns an array of matching [ChargePoint](#chargepoint-object) objects.

---

### GET /api/v1/point/{id}

Get detailed information about a specific charge point.

**Path Parameters:**

| Parameter | Type | Required | Description |
|-----------|------|----------|-------------|
| id | string | Yes | Charge point ID |

**Success Response:**

```json
{
  "charge_point_id": "CP001",
  "is_enabled": true,
  "title": "Fast Charger 1",
  "description": "50kW DC fast charger",
  "model": "Model X",
  "serial_number": "SN123456",
  "vendor": "ChargerCo",
  "firmware_version": "1.2.3",
  "status": "Available",
  "error_code": "",
  "info": "",
  "event_time": "2024-01-15T10:30:00Z",
  "is_online": true,
  "status_time": "2024-01-15T10:30:00Z",
  "address": "123 Main St",
  "access_type": "public",
  "access_level": 0,
  "location": {
    "latitude": 40.7128,
    "longitude": -74.0060
  },
  "connectors": [
    {
      "connector_id": 1,
      "connector_id_name": "CCS",
      "charge_point_id": "CP001",
      "type": "CCS",
      "status": "Available",
      "status_time": "2024-01-15T10:30:00Z",
      "state": "available",
      "info": "",
      "vendor_id": "",
      "error_code": "",
      "power": 50000,
      "current_transaction_id": 0
    }
  ]
}
```

---

### POST /api/v1/point/{id}

Update a charge point's configuration. Admin only (403 for anyone else).
`charge_point_id` in the body must equal the id in the path, otherwise 400.

**Path Parameters:**

| Parameter | Type | Required | Description |
|-----------|------|----------|-------------|
| id | string | Yes | Charge point ID |

**Request Body:**

[ChargePoint](#chargepoint-object) object with fields to update.

```json
{
  "charge_point_id": "CP001",
  "is_enabled": true,
  "title": "Updated Title",
  "description": "Updated description"
}
```

**Success Response:**

Returns the updated [ChargePoint](#chargepoint-object) object.

---

### GET /api/v1/point/{id}/password

Whether the charge point has a password for its OCPP connection (HTTP Basic
auth). Admin only. Neither the password nor its hash is ever returned.

**Success Response:**

```json
{
  "charge_point_id": "CP001",
  "is_set": true,
  "updated_at": "2026-12-22T10:00:00Z"
}
```

`updated_at` is absent when `is_set` is false.

**Errors:** 401 no token, 403 not an admin, 404 unknown charge point.

---

### PUT /api/v1/point/{id}/password

Set or replace the password of the charge point. Admin only. The central
system uses it within a minute; the same password must be set on the station.

**Request Body:**

```json
{
  "password": "<password>"
}
```

16 to 20 characters, latin letters and digits only, at least one letter outside
a-f (upper case included).

**Success Response:** as for GET.

**Errors:** 400 password against the rules or invalid body, 401 no token, 403
not an admin, 404 unknown charge point.

---

## Transactions

### GET /api/v1/transactions/active

List all active (in-progress) charging sessions for the authenticated user.

**Success Response:**

Returns an array of [ChargeState](#chargestate-object) objects representing active charging sessions.

```json
[
  {
    "transaction_id": 12345,
    "connector_id": 1,
    "connector": {
      "connector_id": 1,
      "type": "CCS",
      "status": "Charging",
      "power": 50000
    },
    "charge_point_id": "CP001",
    "charge_point_title": "Fast Charger 1",
    "charge_point_address": "123 Main St",
    "time_started": "2024-01-15T09:00:00Z",
    "meter_start": 0,
    "duration": 1800,
    "consumed": 7500,
    "power_rate": 7200,
    "price": 263,
    "payment_billed": 0,
    "status": "Charging",
    "is_charging": true,
    "can_stop": true,
    "meter_values": [
      {
        "transaction_id": 12345,
        "value": 7500,
        "power_rate": 7200,
        "consumed_energy": 7500,
        "price": 263,
        "time": "2024-01-15T09:30:00Z",
        "minute": 30
      }
    ],
    "id_tag": "TAG001",
    "payment_plan": {
      "plan_id": "standard",
      "price_per_kwh": 35
    },
    "payment_method": {
      "identifier": "pm_123abc",
      "card_brand": "visa",
      "card_number": "****1234"
    },
    "payment_orders": []
  }
]
```

**Response Fields:**

See [ChargeState Object](#chargestate-object) for field descriptions.

---

### GET /api/v1/transactions/list

List transactions for the authenticated user, with optional filtering for admin/operator users.

**Query Parameters (Admin/Operator only):**

| Parameter | Type | Required | Description |
|-----------|------|----------|-------------|
| from | string | No | Start date filter (inclusive), format: `YYYY-MM-DD` |
| to | string | No | End date filter (inclusive), format: `YYYY-MM-DD` or `YYYY-MM-DDTHH:mm:ss` |
| username | string | No | Filter by user's username (via UserTag.username) |
| id_tag | string | No | Filter by RFID tag ID |
| charge_point_id | string | No | Filter by charge point identifier |
| location_id | string | No | Only the charge points of this location (`charge_points.location_id`); with `charge_point_id` it must belong there, otherwise the result is empty |

**Behavior:**

- **Regular users**: Returns the user's own transactions (no filters applied)
- **Admin/Operator with filters**: Returns filtered transactions across all users
- **Admin/Operator without filters**: Returns the user's own transactions (legacy behavior)

**Example Requests:**

```
GET /api/v1/transactions/list?from=2024-01-01&to=2024-01-31T23:59:59
GET /api/v1/transactions/list?username=john.doe
GET /api/v1/transactions/list?charge_point_id=CP001
GET /api/v1/transactions/list?from=2024-01-01&to=2024-01-31&charge_point_id=CP001
```

**Success Response:**

Returns an array of [Transaction](#transaction-object) objects, sorted by `time_start` descending (newest first).

---

### GET /api/v1/transactions/list/{period}

List transactions filtered by time period.

**Path Parameters:**

| Parameter | Type | Required | Description |
|-----------|------|----------|-------------|
| period | string | Yes | Time period filter (e.g., "day", "week", "month") |

**Success Response:**

Returns an array of [Transaction](#transaction-object) objects within the specified period.

---

### GET /api/v1/transactions/recent

Get recent charge points used by the authenticated user.

**Success Response:**

Returns charge points from the user's recent transactions.

---

### GET /api/v1/transactions/info/{id}

Get detailed state information about a specific transaction.

**Path Parameters:**

| Parameter | Type | Required | Description |
|-----------|------|----------|-------------|
| id | integer | Yes | Transaction ID |

**Success Response:**

Returns a [ChargeState](#chargestate-object) object with transaction details and current state.

**Another user's session.** Any signed-in user may open a session on a
shared station, but only the session's owner (its `user_tag.user_id`, or
for a session without one an `id_tag` registered to the user), admins and
operators get it in full. Everyone else gets `price`, `payment_billed`,
`payment_amount`, `payment_order` and every `meter_values[].price` as `0`,
and no `payment_method`, `payment_orders`, `payment_error`, `payment_plan`,
`tariff`, `username`, `id_tag`, `id_tag_note` or `user_tag`.

```json
{
  "transaction_id": 12345,
  "connector_id": 1,
  "connector": {
    "connector_id": 1,
    "type": "CCS",
    "status": "Finishing",
    "power": 50000
  },
  "charge_point_id": "CP001",
  "charge_point_title": "Fast Charger 1",
  "charge_point_address": "123 Main St",
  "time_started": "2024-01-15T09:00:00Z",
  "meter_start": 0,
  "duration": 5400,
  "consumed": 15000,
  "power_rate": 0,
  "price": 525,
  "payment_billed": 525,
  "status": "Finishing",
  "is_charging": false,
  "can_stop": false,
  "meter_values": [
    {
      "transaction_id": 12345,
      "value": 15000,
      "power_rate": 7200,
      "battery_level": 80,
      "consumed_energy": 15000,
      "price": 525,
      "time": "2024-01-15T10:30:00Z",
      "minute": 90
    }
  ],
  "id_tag": "TAG001",
  "payment_plan": {
    "plan_id": "standard",
    "description": "Standard Plan",
    "price_per_kwh": 35
  },
  "payment_method": {
    "identifier": "pm_123abc",
    "card_brand": "visa",
    "card_number": "****1234"
  },
  "payment_orders": [
    {
      "order": 1001,
      "amount": 525,
      "is_completed": true
    }
  ]
}
```

**Response Fields:**

See [ChargeState Object](#chargestate-object) for field descriptions.

---

## Payments

### GET /api/v1/payment/methods

List saved payment methods for the authenticated user.

**Success Response:**

Returns an array of [PaymentMethod](#paymentmethod-object) objects.

```json
[
  {
    "description": "My Visa Card",
    "identifier": "pm_123abc",
    "card_number": "****1234",
    "card_type": "credit",
    "card_brand": "visa",
    "card_country": "US",
    "expiry_date": "12/25",
    "is_default": true,
    "user_id": "uid123",
    "user_name": "user@example.com"
  }
]
```

---

### POST /api/v1/payment/save

Save a new payment method.

**Request Body:**

```json
{
  "description": "My New Card",
  "identifier": "pm_new123"
}
```

**Request Fields:**

| Field | Type | Required | Description |
|-------|------|----------|-------------|
| description | string | No | Friendly name for the payment method |
| identifier | string | Yes | Payment method identifier from payment provider |

**Success Response:**

Returns the saved [PaymentMethod](#paymentmethod-object) object.

---

### POST /api/v1/payment/update

Update an existing payment method.

**Request Body:**

```json
{
  "identifier": "pm_123abc",
  "description": "Updated Card Name",
  "is_default": true
}
```

**Success Response:**

Returns the updated [PaymentMethod](#paymentmethod-object) object.

---

### POST /api/v1/payment/delete

Delete a payment method.

**Request Body:**

```json
{
  "identifier": "pm_123abc"
}
```

**Success Response:**

Returns the deleted [PaymentMethod](#paymentmethod-object) object.

---

### POST /api/v1/payment/order

Create a payment order for enrolling a card. Sessions are charged by the
server, not through this endpoint.

**Request Body:**

```json
{
  "amount": 0,
  "currency": "978",
  "description": "Card registration"
}
```

**Request Fields:**

| Field | Type | Required | Description |
|-------|------|----------|-------------|
| amount | integer | No | Amount in cents, 0 allowed; refunded after the card is saved |
| currency | string | Yes | 3-character currency code (e.g., "978" for EUR) |
| description | string | No | Payment description |
| identifier | string | No | A card of the signed-in user; empty for a new card |
| order | integer | No | 0 or absent for a new order. A number returns the user's own open order as stored and changes nothing |
| transaction_id | integer | No | 0 or absent; anything else is refused |
| mode | string | No | `web` adds the signed Redsys form to the answer; needs `return_url_ok` and `return_url_ko`, `language` is optional |

Other fields of the order (owner, state, times, refund) are set by the server;
sent values are ignored.

**Success Response:**

```json
{
  "transaction_id": 0,
  "order": 1001,
  "user_id": "uid123",
  "user_name": "user@example.com",
  "amount": 0,
  "currency": "978",
  "description": "Card registration",
  "identifier": "",
  "is_completed": false,
  "result": "",
  "date": "",
  "time_opened": "2024-01-15T10:30:00Z",
  "time_closed": "0001-01-01T00:00:00Z",
  "refund_amount": 0,
  "refund_time": "0001-01-01T00:00:00Z"
}
```

With `mode: "web"` also `form_url`, `Ds_SignatureVersion`,
`Ds_MerchantParameters` and `Ds_Signature`.

**Error Response (400):** invalid body, a `transaction_id`, a card that is not
the user's, or `order is not available` - one text for an order that is someone
else's, closed or missing.

---

## Reports

All report endpoints accept the following query parameters:

| Parameter | Type | Required | Description |
|-----------|------|----------|-------------|
| from | string | Yes | Start date (YYYY-MM-DD) |
| to | string | Yes | End date (YYYY-MM-DD) |
| group | string | No | User group filter |

### GET /api/v1/report/month

Get monthly aggregated statistics.

**Query Parameters:**

| Parameter | Type | Required | Description |
|-----------|------|----------|-------------|
| from | string | Yes | Start date |
| to | string | Yes | End date |
| group | string | No | User group filter |
| location_id | string | No | Only the sessions on the charge points of this location; absent or empty is the whole network |

**Success Response:**

Returns an array of monthly statistics objects.

---

### GET /api/v1/report/user

Get user-based statistics.

**Query Parameters:**

Same as [GET /report/month](#get-apiv1reportmonth).

**Success Response:**

Returns an array of per-user statistics objects.

---

### GET /api/v1/report/charger

Get charger-based statistics.

**Query Parameters:**

Same as [GET /report/month](#get-apiv1reportmonth).

**Success Response:**

Returns an array of per-charger statistics objects.

---

### GET /api/v1/report/uptime

Get station uptime/downtime statistics over a period.

**Query Parameters:**

| Parameter | Type | Required | Description |
|-----------|------|----------|-------------|
| from | string | Yes | Start date (RFC3339 format, e.g., `2024-01-01T00:00:00Z`) |
| to | string | Yes | End date (RFC3339 format, e.g., `2024-01-31T23:59:59Z`) |
| charge_point_id | string | No | Filter by specific charge point ID |
| location_id | string | No | Only the charge points of this location (`charge_points.location_id`); with `charge_point_id` it must belong there, otherwise the result is empty |

**Note:** `to` must be after `from`.

**Success Response:**

Returns an array of [StationUptime](#stationuptime-object) objects.

```json
[
  {
    "charge_point_id": "CP001",
    "online_seconds": 2592000,
    "offline_seconds": 86400,
    "online_minutes": 43200.0,
    "offline_minutes": 1440.0,
    "uptime_percent": 96.77,
    "final_state": "ONLINE"
  },
  {
    "charge_point_id": "CP002",
    "online_seconds": 2678400,
    "offline_seconds": 0,
    "online_minutes": 44640.0,
    "offline_minutes": 0.0,
    "uptime_percent": 100.0,
    "final_state": "ONLINE"
  }
]
```

**Error Responses:**

| Status | Description |
|--------|-------------|
| 400 | Invalid parameters or `to` before `from` |
| 401 | Not authenticated |
| 403 | Insufficient permissions (requires reports access) |

---

### GET /api/v1/report/status

Get current connection status for stations.

**Query Parameters:**

| Parameter | Type | Required | Description |
|-----------|------|----------|-------------|
| charge_point_id | string | No | Filter by specific charge point ID |
| location_id | string | No | Only the charge points of this location (`charge_points.location_id`); with `charge_point_id` it must belong there, otherwise the result is empty |

**Success Response:**

Returns an array of [StationStatus](#stationstatus-object) objects.

```json
[
  {
    "charge_point_id": "CP001",
    "state": "ONLINE",
    "since": "2024-01-30T14:30:00Z",
    "duration_seconds": 86400,
    "duration_minutes": 1440.0,
    "last_event_text": "registered"
  },
  {
    "charge_point_id": "CP002",
    "state": "OFFLINE",
    "since": "2024-01-31T08:15:00Z",
    "duration_seconds": 3600,
    "duration_minutes": 60.0,
    "last_event_text": "unregistered"
  }
]
```

**Error Responses:**

| Status | Description |
|--------|-------------|
| 400 | Invalid parameters |
| 401 | Not authenticated |
| 403 | Insufficient permissions (requires reports access) |

---

## Central System

### POST /api/v1/csc

Send a command to the central system (OCPP backend).

**Request Body:**

```json
{
  "charge_point_id": "CP001",
  "connector_id": 1,
  "feature_name": "RemoteStartTransaction",
  "payload": "TAG001"
}
```

**Request Fields:**

| Field | Type | Required | Description |
|-------|------|----------|-------------|
| charge_point_id | string | No | Target charge point ID |
| connector_id | integer | No | Target connector ID |
| feature_name | string | Yes | OCPP feature name |
| payload | string | No | Command payload/parameters |

**Common Feature Names:**

| Feature | Description | Payload |
|---------|-------------|---------|
| RemoteStartTransaction | Start charging | ID tag string |
| RemoteStopTransaction | Stop charging | Transaction ID |
| Reset | Reset charge point | "Soft" or "Hard" |
| UnlockConnector | Unlock connector | - |
| GetConfiguration | Get configuration | - |
| ChangeConfiguration | Change configuration | Key=Value |

**Success Response:**

Returns the central system response (varies by command).

---

## Utility

### GET /api/v1/log/{name}

Read log entries by name. Admins and operators only: the logs carry RFID tags
in clear and the payment log (P-232; before it any signed-in user could read them).

**Path Parameters:**

| Parameter | Type | Required | Description |
|-----------|------|----------|-------------|
| name | string | Yes | `sys` (OCPP events, from evsys), `back` (this service), `pay` (payments) or `errors` (connector errors, from evsys) |

**Query Parameters:** `from`, `to`, `charge_point_id` and `location_id` (sys and errors only; `back` and `pay` records have no charge point and ignore both), `limit`.

**Success Response:**

Returns log entries, newest first; the structure depends on the log.

**Error Responses:**

| Status | Description |
|--------|-------------|
| 400 | Failed to read the log |
| 401 | No or invalid token |
| 403 | Insufficient permissions (not admin/operator) |

---

## MCP and OAuth

Enabled with `mcp.enabled`. The MCP endpoint `POST /api/v1/mcp` takes OAuth
access tokens, not user API tokens, and the OAuth endpoints under
`/api/v1/oauth/` follow RFC 6749/7591/7009/8414/9728 rather than the response
format of this document. The consent calls evsys-front makes with the user's
API token:

- `GET /api/v1/oauth/requests/{id}` - pending request: `client_name`, `redirect_host`, `expires_at`, `can_approve`
- `POST /api/v1/oauth/requests/{id}/approve` - `{redirect_url}`; 403 unless admin or operator
- `POST /api/v1/oauth/requests/{id}/deny` - `{redirect_url}`

See [mcp.md](mcp.md) for the flow, the endpoints and the tools.

---

## WebSocket

Connect to `/ws` for real-time updates. See [API Structure](api-structure.md#websocket-interface) for connection details.

### WebSocket Request

```json
{
  "token": "your-auth-token",
  "charge_point_id": "CP001",
  "connector_id": 1,
  "transaction_id": 12345,
  "command": "StartTransaction"
}
```

**Fields:**

| Field | Type | Required | Description |
|-------|------|----------|-------------|
| token | string | Yes | Authentication token |
| charge_point_id | string | No | Target charge point |
| connector_id | integer | No | Target connector |
| transaction_id | integer | No | Transaction ID (for stop/listen) |
| command | string | Yes | Command name |

**Commands:**

| Command | Description |
|---------|-------------|
| StartTransaction | Start charging session |
| StopTransaction | Stop charging session |
| CheckStatus | Check user's current status |
| ListenTransaction | Subscribe to meter value updates; `price` only for the session's owner, admins and operators (others: absent, `meter_value.price` 0) |
| StopListenTransaction | Unsubscribe from updates |
| ListenChargePoints | Subscribe to charge point events |
| ListenLog | Subscribe to log events; admins and operators only, anyone else gets `{status: error, stage: info}` and keeps the current subscription |
| PingConnection | Keep-alive ping |

---

### WebSocket Response

```json
{
  "status": "success",
  "stage": "start",
  "info": "Transaction started: 12345",
  "id": 12345,
  "progress": 100,
  "power": 15000,
  "power_rate": 7200,
  "soc": 45,
  "price": 175,
  "minute": 30,
  "connector_id": 1,
  "connector_status": "Charging",
  "data": "",
  "meter_value": {
    "transaction_id": 12345,
    "value": 15000,
    "power_rate": 7200,
    "battery_level": 45,
    "consumed_energy": 15000,
    "price": 175,
    "time": "2024-01-15T09:30:00Z",
    "timestamp": 1705312200,
    "minute": 30,
    "unit": "Wh",
    "measurand": "Energy.Active.Import.Register",
    "connector_id": 1,
    "connector_status": "Charging"
  }
}
```

**Status Values:**

| Status | Description |
|--------|-------------|
| success | Operation completed successfully |
| error | Operation failed |
| waiting | Operation in progress |
| ping | Keep-alive response |
| value | Meter value update |
| event | Event notification |

**Stage Values:**

| Stage | Description |
|-------|-------------|
| start | Transaction start phase |
| stop | Transaction stop phase |
| info | Information message |
| log-event | Log event subscription |
| charge-point-event | Charge point event subscription (default); for users who are not admins or operators the RFID tag in `info` is masked to `••••` + last 4 characters (4 or fewer: `••••`) |

---

## Data Objects Reference

### User Object

```json
{
  "username": "string",
  "password": "string",
  "name": "string",
  "role": "string",
  "access_level": 0,
  "email": "string",
  "payment_plan": "string",
  "group": "string",
  "token": "string",
  "user_id": "string",
  "date_registered": "2024-01-01T00:00:00Z",
  "last_seen": "2024-01-15T10:30:00Z"
}
```

### Location Object

```json
{
  "id": "string (max 39 chars)",
  "roaming": false,
  "name": "string (max 255 chars)",
  "address": "string (max 45 chars)",
  "city": "string (max 45 chars)",
  "postal_code": "string (max 10 chars)",
  "country": "string (ISO 3166-1 alpha-3)",
  "coordinates": { "latitude": 0.0, "longitude": 0.0 },
  "power_limit": 0,
  "default_power_limit": 0,
  "charge_points": []
}
```

### ChargePoint Object

```json
{
  "charge_point_id": "string",
  "is_enabled": true,
  "title": "string",
  "description": "string",
  "model": "string",
  "serial_number": "string",
  "vendor": "string",
  "firmware_version": "string",
  "status": "string",
  "error_code": "string",
  "info": "string",
  "event_time": "2024-01-01T00:00:00Z",
  "is_online": true,
  "status_time": "2024-01-01T00:00:00Z",
  "address": "string",
  "access_type": "string",
  "access_level": 0,
  "location": { "latitude": 0.0, "longitude": 0.0 },
  "connectors": []
}
```

### Connector Object

```json
{
  "connector_id": 1,
  "connector_id_name": "string",
  "charge_point_id": "string",
  "type": "string",
  "status": "string",
  "status_time": "2024-01-01T00:00:00Z",
  "state": "string",
  "info": "string",
  "vendor_id": "string",
  "error_code": "string",
  "power": 0,
  "current_transaction_id": 0
}
```

### ChargeState Object

Represents an active or recent charging session with real-time state information.

```json
{
  "transaction_id": 0,
  "connector_id": 0,
  "connector": {},
  "charge_point_id": "string",
  "charge_point_title": "string",
  "charge_point_address": "string",
  "time_started": "2024-01-01T00:00:00Z",
  "meter_start": 0,
  "duration": 0,
  "consumed": 0,
  "power_rate": 0,
  "price": 0,
  "payment_billed": 0,
  "status": "string",
  "is_charging": true,
  "can_stop": true,
  "meter_values": [],
  "id_tag": "string",
  "payment_plan": {},
  "payment_method": {},
  "payment_orders": []
}
```

| Field | Type | Description |
|-------|------|-------------|
| transaction_id | integer | Unique transaction identifier |
| connector_id | integer | Connector being used |
| connector | object | [Connector](#connector-object) details |
| charge_point_id | string | Charge point identifier |
| charge_point_title | string | Charge point display name |
| charge_point_address | string | Charge point address |
| time_started | string | Session start time (ISO 8601) |
| meter_start | integer | Starting meter value (Wh) |
| duration | integer | Session duration in seconds |
| consumed | integer | Energy consumed (Wh) |
| power_rate | integer | Current power rate (W) |
| price | integer | Current price in cents |
| payment_billed | integer | Amount already billed in cents |
| status | string | Connector status (e.g., Charging, Finishing) |
| is_charging | boolean | Whether actively charging |
| can_stop | boolean | Whether current user can stop the session |
| meter_values | array | Array of [TransactionMeter](#transactionmeter-object) readings |
| id_tag | string | RFID tag used to start the session |
| payment_plan | object | [PaymentPlan](#paymentplan-object) applied |
| payment_method | object | [PaymentMethod](#paymentmethod-object) used |
| payment_orders | array | Array of [PaymentOrder](#paymentorder-object) records |

### Transaction Object

```json
{
  "transaction_id": 0,
  "session_id": "string",
  "is_finished": false,
  "connector_id": 0,
  "charge_point_id": "string",
  "id_tag": "string",
  "reservation_id": 0,
  "meter_start": 0,
  "meter_stop": 0,
  "time_start": "2024-01-01T00:00:00Z",
  "time_stop": "2024-01-01T00:00:00Z",
  "reason": "string",
  "id_tag_note": "string",
  "username": "string",
  "payment_amount": 0,
  "payment_billed": 0,
  "payment_order": 0,
  "payment_plan": {},
  "tariff": {},
  "meter_values": [],
  "payment_method": {},
  "payment_orders": [],
  "user_tag": {},
  "protocol_version": "string",
  "evse_id": 0,
  "metadata": {}
}
```

| Field | Type | Description |
|-------|------|-------------|
| session_id | string | Unique session identifier |
| reason | string | Transaction stop reason |
| id_tag_note | string | Note about the ID tag |
| username | string | Associated username |
| tariff | object | Pricing tariff details |
| payment_method | object | Payment method used |
| payment_orders | array | Multiple payment orders |
| protocol_version | string | OCPP version (ocpp1.6, ocpp2.0.1, ocpp2.1) |
| evse_id | integer | EVSE ID (OCPP 2.0+) |
| metadata | object | Flexible metadata storage |

### Tariff Object

```json
{
  "tariff_id": "string",
  "description": "string"
}
```

### PaymentMethod Object

```json
{
  "description": "string",
  "identifier": "string (required)",
  "card_number": "string",
  "card_type": "string",
  "card_brand": "string",
  "card_country": "string",
  "expiry_date": "string",
  "is_default": false,
  "user_id": "string",
  "user_name": "string",
  "fail_count": 0,
  "merchant_cof_txnid": "string"
}
```

### PaymentOrder Object

```json
{
  "transaction_id": 0,
  "order": 0,
  "user_id": "string",
  "user_name": "string",
  "amount": 0,
  "currency": "string",
  "description": "string",
  "identifier": "string",
  "is_completed": false,
  "result": "string",
  "date": "string",
  "time_opened": "2024-01-01T00:00:00Z",
  "time_closed": "2024-01-01T00:00:00Z",
  "refund_amount": 0,
  "refund_time": "2024-01-01T00:00:00Z"
}
```

### PaymentPlan Object

```json
{
  "plan_id": "string",
  "description": "string",
  "is_default": false,
  "is_active": false,
  "price_per_kwh": 0,
  "price_per_hour": 0,
  "start_time": "string",
  "end_time": "string"
}
```

### UserTag Object

```json
{
  "username": "string",
  "user_id": "string",
  "id_tag": "string",
  "source": "string",
  "is_enabled": true,
  "local": false,
  "note": "string",
  "date_registered": "2024-01-01T00:00:00Z",
  "last_seen": "2024-01-01T00:00:00Z"
}
```

### TransactionMeter Object

```json
{
  "transaction_id": 0,
  "value": 0,
  "power_rate": 0,
  "battery_level": 0,
  "consumed_energy": 0,
  "price": 0,
  "time": "2024-01-01T00:00:00Z",
  "timestamp": 0,
  "minute": 0,
  "unit": "string",
  "measurand": "string",
  "connector_id": 0,
  "connector_status": "string"
}
```

### GeoLocation Object

```json
{
  "latitude": 0.0,
  "longitude": 0.0
}
```

### StationUptime Object

Represents uptime/downtime statistics for a station over a period.

```json
{
  "charge_point_id": "string",
  "online_seconds": 0,
  "offline_seconds": 0,
  "online_minutes": 0.0,
  "offline_minutes": 0.0,
  "uptime_percent": 0.0,
  "final_state": "ONLINE"
}
```

| Field | Type | Description |
|-------|------|-------------|
| charge_point_id | string | Station identifier |
| online_seconds | integer | Total online time in seconds |
| offline_seconds | integer | Total offline time in seconds |
| online_minutes | number | Total online time in minutes |
| offline_minutes | number | Total offline time in minutes |
| uptime_percent | number | Uptime percentage (0-100) |
| final_state | string | Station state at end of period: `ONLINE`, `OFFLINE`, or `UNKNOWN` |

### StationStatus Object

Represents the current connection status for a station.

```json
{
  "charge_point_id": "string",
  "state": "ONLINE",
  "since": "2024-01-01T00:00:00Z",
  "duration_seconds": 0,
  "duration_minutes": 0.0,
  "last_event_text": "string"
}
```

| Field | Type | Description |
|-------|------|-------------|
| charge_point_id | string | Station identifier |
| state | string | Current connection state: `ONLINE`, `OFFLINE`, or `UNKNOWN` |
| since | string | When current state began (ISO 8601) |
| duration_seconds | integer | Time in current state in seconds |
| duration_minutes | number | Time in current state in minutes |
| last_event_text | string | Text of last status event (e.g., "registered", "unregistered") |

### GET /api/v1/report/concurrency

Per location: when charging sessions ran at the same time, the amperage the load
balancer assigned them, and the highest load the site actually supplied.

Two peaks are reported and they answer different questions.
`peak_assigned_amps` is the sum of the limits the balancer handed out — what the
site was *permitted* to draw. `peak_power_watts` is measured from the meter
values the chargers reported — what it *did* draw. A permitted total that is
never approached means the limits are not binding; a draw above it means a limit
was not in force.

**Query Parameters:**

| Parameter | Type | Required | Description |
|-----------|------|----------|-------------|
| from | string | Yes | Start date |
| to | string | Yes | End date; must be after `from` |
| location_id | string | No | Restrict to one location; omitted reports every location with activity |
| min_sessions | integer | No | Minimum concurrent sessions for a segment to be listed. Default 2 — overlaps only. `1` returns the whole timeline |

`min_sessions` selects what is listed, not what is measured: the summary fields
and `levels` are computed over every segment regardless.

**Success Response:**

Returns an array of one object per location that has something to report — at
least one session overlapping the window, or measured power inside it. A
location whose only session touches the edge of the range is omitted rather than
returned as a row of zeroes.

```json
{
  "location_id": "loc1",
  "location_name": "Main site",
  "from": "2026-08-22T00:00:00Z",
  "to": "2026-08-29T00:00:00Z",
  "sessions": 54,
  "max_sessions": 4,
  "overlap_seconds": 21528,
  "peak_assigned_amps": 435,
  "peak_assigned_at": "2026-08-22T12:29:33Z",
  "peak_power_watts": 104000,
  "peak_power_at": "2026-08-22T12:31:00Z",
  "peak_power_sessions": 4,
  "levels": [
    { "sessions": 0, "seconds": 429804 },
    { "sessions": 1, "seconds": 72900 },
    { "sessions": 2, "seconds": 18036 }
  ],
  "segments": [
    {
      "from": "2026-08-22T12:01:29Z",
      "to": "2026-08-22T12:07:51Z",
      "seconds": 382,
      "sessions": 2,
      "assigned_amps": 265,
      "detail": [
        { "transaction_id": 4813, "charge_point_id": "PE00001", "connector_id": 1, "power_limit": 150 },
        { "transaction_id": 4814, "charge_point_id": "PE00005", "connector_id": 2, "power_limit": 115 }
      ]
    }
  ],
  "truncated": false
}
```

| Field | Type | Description |
|-------|------|-------------|
| location_id | string | Location identifier |
| location_name | string | Location name, omitted when the location document has none |
| sessions | integer | Sessions overlapping the window, including those starting before it or running past its end |
| max_sessions | integer | Highest number of sessions charging at once |
| overlap_seconds | integer | Time with at least two sessions charging |
| peak_assigned_amps | integer | Highest sum of assigned limits over any segment — permitted, not measured |
| peak_assigned_at | string | Start of the segment where that peak occurred; omitted when no limit was assigned |
| peak_power_watts | number | Highest concurrent draw measured from meter values, resolved to the minute |
| peak_power_at | string | The minute the measured peak occurred in; omitted when no power was reported |
| peak_power_sessions | integer | Sessions drawing power in that minute |
| levels | array | Seconds spent at each concurrency count, ascending from 0 |
| segments | array | Stretches with an unchanging set of sessions, in time order, filtered by `min_sessions` |
| truncated | boolean | Present when the segment list was capped at 2000; the summary fields stay exact |

**Notes:**

- A segment boundary is a session start or stop, so a segment is the longest
  interval that can be described by one answer to "who is charging, under what
  limit".
- Sessions are clamped to the window. A session still running has no stop time;
  the window's end stands in for one.
- `peak_power_watts` is `0` when no session in the window reported power. That is
  not the same as an idle site — chargers that do not send MeterValues, or send
  them without a power measurand, are invisible to it while still drawing.
- A charge point with no `location_id` is excluded: it cannot be attributed to a
  supply.
- Sessions with no recorded `power_limit` count toward concurrency but add
  nothing to `assigned_amps`.
