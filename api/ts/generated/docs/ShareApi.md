# ShareApi

All URIs are relative to *http://localhost:8080/api/v1*

|Method | HTTP request | Description|
|------------- | ------------- | -------------|
|[**addUserToShare**](#addusertoshare) | **POST** /share/{shareID}/accessors | Add a user to a file share|
|[**createFileShare**](#createfileshare) | **POST** /share/file | Share a file|
|[**deleteFileShare**](#deletefileshare) | **DELETE** /share/{shareID} | Delete a file share|
|[**getFileShare**](#getfileshare) | **GET** /share/{shareID} | Get a file share|
|[**removeUserFromShare**](#removeuserfromshare) | **DELETE** /share/{shareID}/accessors/{username} | Remove a user from a file share|
|[**updateFileShare**](#updatefileshare) | **PATCH** /share/{shareID} | Update a file share|
|[**updateShareAccessorPermissions**](#updateshareaccessorpermissions) | **PATCH** /share/{shareID}/accessors/{username} | Update a share\&#39;s user permissions|

# **addUserToShare**
> ShareInfo addUserToShare(request)


### Example

```typescript
import {
    ShareApi,
    Configuration,
    AddUserParams
} from './api';

const configuration = new Configuration();
const apiInstance = new ShareApi(configuration);

let shareID: string; //Share ID (default to undefined)
let request: AddUserParams; //Share Accessors

const { status, data } = await apiInstance.addUserToShare(
    shareID,
    request
);
```

### Parameters

|Name | Type | Description  | Notes|
|------------- | ------------- | ------------- | -------------|
| **request** | **AddUserParams**| Share Accessors | |
| **shareID** | [**string**] | Share ID | defaults to undefined|


### Return type

**ShareInfo**

### Authorization

No authorization required

### HTTP request headers

 - **Content-Type**: Not defined
 - **Accept**: application/json


### HTTP response details
| Status code | Description | Response headers |
|-------------|-------------|------------------|
|**200** | OK |  -  |
|**400** | Bad Request |  -  |
|**404** | Not Found |  -  |

[[Back to top]](#) [[Back to API list]](../README.md#documentation-for-api-endpoints) [[Back to Model list]](../README.md#documentation-for-models) [[Back to README]](../README.md)

# **createFileShare**
> ShareInfo createFileShare(request)


### Example

```typescript
import {
    ShareApi,
    Configuration,
    FileShareParams
} from './api';

const configuration = new Configuration();
const apiInstance = new ShareApi(configuration);

let request: FileShareParams; //New File Share Params

const { status, data } = await apiInstance.createFileShare(
    request
);
```

### Parameters

|Name | Type | Description  | Notes|
|------------- | ------------- | ------------- | -------------|
| **request** | **FileShareParams**| New File Share Params | |


### Return type

**ShareInfo**

### Authorization

No authorization required

### HTTP request headers

 - **Content-Type**: Not defined
 - **Accept**: application/json


### HTTP response details
| Status code | Description | Response headers |
|-------------|-------------|------------------|
|**200** | New File Share |  -  |
|**400** | Bad Request |  -  |
|**409** | Conflict |  -  |

[[Back to top]](#) [[Back to API list]](../README.md#documentation-for-api-endpoints) [[Back to Model list]](../README.md#documentation-for-models) [[Back to README]](../README.md)

# **deleteFileShare**
> deleteFileShare()


### Example

```typescript
import {
    ShareApi,
    Configuration
} from './api';

const configuration = new Configuration();
const apiInstance = new ShareApi(configuration);

let shareID: string; //Share ID (default to undefined)

const { status, data } = await apiInstance.deleteFileShare(
    shareID
);
```

### Parameters

|Name | Type | Description  | Notes|
|------------- | ------------- | ------------- | -------------|
| **shareID** | [**string**] | Share ID | defaults to undefined|


### Return type

void (empty response body)

### Authorization

No authorization required

### HTTP request headers

 - **Content-Type**: Not defined
 - **Accept**: Not defined


### HTTP response details
| Status code | Description | Response headers |
|-------------|-------------|------------------|
|**200** | OK |  -  |
|**404** | Not Found |  -  |

[[Back to top]](#) [[Back to API list]](../README.md#documentation-for-api-endpoints) [[Back to Model list]](../README.md#documentation-for-models) [[Back to README]](../README.md)

# **getFileShare**
> ShareInfo getFileShare()

Only the share owner receives the owner, the accessors and all permissions. Other viewers receive only the permissions entry that applies to them

### Example

```typescript
import {
    ShareApi,
    Configuration
} from './api';

const configuration = new Configuration();
const apiInstance = new ShareApi(configuration);

let shareID: string; //Share ID (default to undefined)

const { status, data } = await apiInstance.getFileShare(
    shareID
);
```

### Parameters

|Name | Type | Description  | Notes|
|------------- | ------------- | ------------- | -------------|
| **shareID** | [**string**] | Share ID | defaults to undefined|


### Return type

**ShareInfo**

### Authorization

No authorization required

### HTTP request headers

 - **Content-Type**: Not defined
 - **Accept**: application/json


### HTTP response details
| Status code | Description | Response headers |
|-------------|-------------|------------------|
|**200** | File Share |  -  |
|**404** | Not Found |  -  |

[[Back to top]](#) [[Back to API list]](../README.md#documentation-for-api-endpoints) [[Back to Model list]](../README.md#documentation-for-models) [[Back to README]](../README.md)

# **removeUserFromShare**
> ShareInfo removeUserFromShare()


### Example

```typescript
import {
    ShareApi,
    Configuration
} from './api';

const configuration = new Configuration();
const apiInstance = new ShareApi(configuration);

let shareID: string; //Share ID (default to undefined)
let username: string; //Username (default to undefined)

const { status, data } = await apiInstance.removeUserFromShare(
    shareID,
    username
);
```

### Parameters

|Name | Type | Description  | Notes|
|------------- | ------------- | ------------- | -------------|
| **shareID** | [**string**] | Share ID | defaults to undefined|
| **username** | [**string**] | Username | defaults to undefined|


### Return type

**ShareInfo**

### Authorization

No authorization required

### HTTP request headers

 - **Content-Type**: Not defined
 - **Accept**: application/json


### HTTP response details
| Status code | Description | Response headers |
|-------------|-------------|------------------|
|**200** | OK |  -  |
|**404** | Not Found |  -  |

[[Back to top]](#) [[Back to API list]](../README.md#documentation-for-api-endpoints) [[Back to Model list]](../README.md#documentation-for-models) [[Back to README]](../README.md)

# **updateFileShare**
> ShareInfo updateFileShare(request)


### Example

```typescript
import {
    ShareApi,
    Configuration,
    FileShareParams
} from './api';

const configuration = new Configuration();
const apiInstance = new ShareApi(configuration);

let shareID: string; //Share ID (default to undefined)
let request: FileShareParams; //Updated File Share Params

const { status, data } = await apiInstance.updateFileShare(
    shareID,
    request
);
```

### Parameters

|Name | Type | Description  | Notes|
|------------- | ------------- | ------------- | -------------|
| **request** | **FileShareParams**| Updated File Share Params | |
| **shareID** | [**string**] | Share ID | defaults to undefined|


### Return type

**ShareInfo**

### Authorization

No authorization required

### HTTP request headers

 - **Content-Type**: Not defined
 - **Accept**: application/json


### HTTP response details
| Status code | Description | Response headers |
|-------------|-------------|------------------|
|**200** | Updated File Share |  -  |
|**400** | Bad Request |  -  |
|**409** | Conflict |  -  |

[[Back to top]](#) [[Back to API list]](../README.md#documentation-for-api-endpoints) [[Back to Model list]](../README.md#documentation-for-models) [[Back to README]](../README.md)

# **updateShareAccessorPermissions**
> ShareInfo updateShareAccessorPermissions(request)


### Example

```typescript
import {
    ShareApi,
    Configuration,
    PermissionsParams
} from './api';

const configuration = new Configuration();
const apiInstance = new ShareApi(configuration);

let shareID: string; //Share ID (default to undefined)
let username: string; //Username (default to undefined)
let request: PermissionsParams; //Share Permissions Params

const { status, data } = await apiInstance.updateShareAccessorPermissions(
    shareID,
    username,
    request
);
```

### Parameters

|Name | Type | Description  | Notes|
|------------- | ------------- | ------------- | -------------|
| **request** | **PermissionsParams**| Share Permissions Params | |
| **shareID** | [**string**] | Share ID | defaults to undefined|
| **username** | [**string**] | Username | defaults to undefined|


### Return type

**ShareInfo**

### Authorization

No authorization required

### HTTP request headers

 - **Content-Type**: Not defined
 - **Accept**: application/json


### HTTP response details
| Status code | Description | Response headers |
|-------------|-------------|------------------|
|**200** | OK |  -  |
|**400** | Bad Request |  -  |
|**404** | Not Found |  -  |

[[Back to top]](#) [[Back to API list]](../README.md#documentation-for-api-endpoints) [[Back to Model list]](../README.md#documentation-for-models) [[Back to README]](../README.md)

