# TowersApi

All URIs are relative to *http://localhost:8080/api/v1*

|Method | HTTP request | Description|
|------------- | ------------- | -------------|
|[**createRemote**](#createremote) | **POST** /tower/remote | Create a new remote, and start a backup of a new core|
|[**deleteRemote**](#deleteremote) | **DELETE** /tower/{serverID} | Delete a remote|
|[**enableTraceLogging**](#enabletracelogging) | **POST** /tower/trace | Enable trace logging|
|[**finishRestore**](#finishrestore) | **POST** /tower/restore/{attempt}/finish | Turn the new server into the lost one|
|[**flushCache**](#flushcache) | **DELETE** /tower/cache | Flush Cache|
|[**getBackupChanges**](#getbackupchanges) | **GET** /tower/backup/changes | Get the IDs of the documents that a backup of this server needs|
|[**getBackupContent**](#getbackupcontent) | **GET** /tower/backup/content/{contentID} | Download a content of this server for a backup, also of a deleted file|
|[**getBackupDocuments**](#getbackupdocuments) | **POST** /tower/backup/documents | Get documents of this server for a backup, including password hashes and API keys|
|[**getPagedHistoryActions**](#getpagedhistoryactions) | **GET** /tower/history | Get a page of file actions|
|[**getRemotes**](#getremotes) | **GET** /tower | Get all remotes|
|[**getRestoreContents**](#getrestorecontents) | **GET** /tower/restore/contents | Get the contents that a restore does not have to send any more|
|[**getRunningTasks**](#getrunningtasks) | **GET** /tower/tasks | Get Running Tasks|
|[**getServerHealthStatus**](#getserverhealthstatus) | **GET** /health | Get server health status|
|[**getServerInfo**](#getserverinfo) | **GET** /info | Get server info|
|[**initializeTower**](#initializetower) | **POST** /tower/init | Initialize the target server|
|[**launchBackup**](#launchbackup) | **POST** /tower/{serverID}/backup | Launch backup on a tower|
|[**resetTower**](#resettower) | **POST** /tower/reset | Reset tower|
|[**restoreCore**](#restorecore) | **POST** /tower/{serverID}/restore | Restore a core from its backup on a new server|
|[**saveRestoreContent**](#saverestorecontent) | **PUT** /tower/restore/contents/{contentID} | Send a content of the lost server to the new one|
|[**saveRestoreDocuments**](#saverestoredocuments) | **PUT** /tower/restore/{attempt}/documents/{collection} | Send documents of the lost server to the new one|
|[**startRestore**](#startrestore) | **POST** /tower/restore | Make a blank server wait for a restore|

# **createRemote**
> TowerInfo createRemote(request)


### Example

```typescript
import {
    TowersApi,
    Configuration,
    NewServerParams
} from './api';

const configuration = new Configuration();
const apiInstance = new TowersApi(configuration);

let request: NewServerParams; //New Server Params

const { status, data } = await apiInstance.createRemote(
    request
);
```

### Parameters

|Name | Type | Description  | Notes|
|------------- | ------------- | ------------- | -------------|
| **request** | **NewServerParams**| New Server Params | |


### Return type

**TowerInfo**

### Authorization

No authorization required

### HTTP request headers

 - **Content-Type**: Not defined
 - **Accept**: */*


### HTTP response details
| Status code | Description | Response headers |
|-------------|-------------|------------------|
|**201** | New Server Info |  -  |
|**400** | Bad Request |  -  |
|**401** | Unauthorized |  -  |

[[Back to top]](#) [[Back to API list]](../README.md#documentation-for-api-endpoints) [[Back to Model list]](../README.md#documentation-for-models) [[Back to README]](../README.md)

# **deleteRemote**
> deleteRemote()


### Example

```typescript
import {
    TowersApi,
    Configuration
} from './api';

const configuration = new Configuration();
const apiInstance = new TowersApi(configuration);

let serverID: string; //Server ID to delete (default to undefined)
let role: 'core' | 'backup'; //What the server is for this one, if they back up each other (optional) (default to undefined)

const { status, data } = await apiInstance.deleteRemote(
    serverID,
    role
);
```

### Parameters

|Name | Type | Description  | Notes|
|------------- | ------------- | ------------- | -------------|
| **serverID** | [**string**] | Server ID to delete | defaults to undefined|
| **role** | [**&#39;core&#39; | &#39;backup&#39;**]**Array<&#39;core&#39; &#124; &#39;backup&#39;>** | What the server is for this one, if they back up each other | (optional) defaults to undefined|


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

# **enableTraceLogging**
> enableTraceLogging()


### Example

```typescript
import {
    TowersApi,
    Configuration
} from './api';

const configuration = new Configuration();
const apiInstance = new TowersApi(configuration);

const { status, data } = await apiInstance.enableTraceLogging();
```

### Parameters
This endpoint does not have any parameters.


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

[[Back to top]](#) [[Back to API list]](../README.md#documentation-for-api-endpoints) [[Back to Model list]](../README.md#documentation-for-models) [[Back to README]](../README.md)

# **finishRestore**
> Array<string> finishRestore()


### Example

```typescript
import {
    TowersApi,
    Configuration
} from './api';

const configuration = new Configuration();
const apiInstance = new TowersApi(configuration);

let attempt: string; //ID of the attempt that sent the documents (default to undefined)

const { status, data } = await apiInstance.finishRestore(
    attempt
);
```

### Parameters

|Name | Type | Description  | Notes|
|------------- | ------------- | ------------- | -------------|
| **attempt** | [**string**] | ID of the attempt that sent the documents | defaults to undefined|


### Return type

**Array<string>**

### Authorization

No authorization required

### HTTP request headers

 - **Content-Type**: Not defined
 - **Accept**: application/json


### HTTP response details
| Status code | Description | Response headers |
|-------------|-------------|------------------|
|**200** | Paths of the files that could not be restored |  -  |
|**401** | Unauthorized |  -  |
|**409** | Conflict |  -  |
|**500** | Internal Server Error |  -  |

[[Back to top]](#) [[Back to API list]](../README.md#documentation-for-api-endpoints) [[Back to Model list]](../README.md#documentation-for-models) [[Back to README]](../README.md)

# **flushCache**
> WLResponseInfo flushCache()


### Example

```typescript
import {
    TowersApi,
    Configuration
} from './api';

const configuration = new Configuration();
const apiInstance = new TowersApi(configuration);

const { status, data } = await apiInstance.flushCache();
```

### Parameters
This endpoint does not have any parameters.


### Return type

**WLResponseInfo**

### Authorization

No authorization required

### HTTP request headers

 - **Content-Type**: Not defined
 - **Accept**: application/json


### HTTP response details
| Status code | Description | Response headers |
|-------------|-------------|------------------|
|**200** | Cache flushed successfully |  -  |

[[Back to top]](#) [[Back to API list]](../README.md#documentation-for-api-endpoints) [[Back to Model list]](../README.md#documentation-for-models) [[Back to README]](../README.md)

# **getBackupChanges**
> BackupChanges getBackupChanges()


### Example

```typescript
import {
    TowersApi,
    Configuration
} from './api';

const configuration = new Configuration();
const apiInstance = new TowersApi(configuration);

let collections: Array<string>; //Collections that the backup server knows (default to undefined)
let position: string; //Position from the last backup (optional) (default to undefined)

const { status, data } = await apiInstance.getBackupChanges(
    collections,
    position
);
```

### Parameters

|Name | Type | Description  | Notes|
|------------- | ------------- | ------------- | -------------|
| **collections** | **Array&lt;string&gt;** | Collections that the backup server knows | defaults to undefined|
| **position** | [**string**] | Position from the last backup | (optional) defaults to undefined|


### Return type

**BackupChanges**

### Authorization

No authorization required

### HTTP request headers

 - **Content-Type**: Not defined
 - **Accept**: application/json


### HTTP response details
| Status code | Description | Response headers |
|-------------|-------------|------------------|
|**200** | Changes since the position, or all documents if it is not usable |  -  |
|**400** | Bad Request |  -  |
|**401** | Unauthorized |  -  |
|**500** | Internal Server Error |  -  |

[[Back to top]](#) [[Back to API list]](../README.md#documentation-for-api-endpoints) [[Back to Model list]](../README.md#documentation-for-models) [[Back to README]](../README.md)

# **getBackupContent**
> string getBackupContent()


### Example

```typescript
import {
    TowersApi,
    Configuration
} from './api';

const configuration = new Configuration();
const apiInstance = new TowersApi(configuration);

let contentID: string; //Content ID (default to undefined)

const { status, data } = await apiInstance.getBackupContent(
    contentID
);
```

### Parameters

|Name | Type | Description  | Notes|
|------------- | ------------- | ------------- | -------------|
| **contentID** | [**string**] | Content ID | defaults to undefined|


### Return type

**string**

### Authorization

No authorization required

### HTTP request headers

 - **Content-Type**: Not defined
 - **Accept**: application/octet-stream


### HTTP response details
| Status code | Description | Response headers |
|-------------|-------------|------------------|
|**200** | Content |  -  |
|**401** | Unauthorized |  -  |
|**404** | Not Found |  -  |
|**500** | Internal Server Error |  -  |

[[Back to top]](#) [[Back to API list]](../README.md#documentation-for-api-endpoints) [[Back to Model list]](../README.md#documentation-for-models) [[Back to README]](../README.md)

# **getBackupDocuments**
> { [key: string]: any; } getBackupDocuments(request)


### Example

```typescript
import {
    TowersApi,
    Configuration,
    BackupDocumentsParams
} from './api';

const configuration = new Configuration();
const apiInstance = new TowersApi(configuration);

let request: BackupDocumentsParams; //Collection and IDs of the documents

const { status, data } = await apiInstance.getBackupDocuments(
    request
);
```

### Parameters

|Name | Type | Description  | Notes|
|------------- | ------------- | ------------- | -------------|
| **request** | **BackupDocumentsParams**| Collection and IDs of the documents | |


### Return type

**{ [key: string]: any; }**

### Authorization

No authorization required

### HTTP request headers

 - **Content-Type**: Not defined
 - **Accept**: application/json


### HTTP response details
| Status code | Description | Response headers |
|-------------|-------------|------------------|
|**200** | Those documents that still exist, by ID, as Extended JSON of MongoDB |  -  |
|**400** | Bad Request |  -  |
|**401** | Unauthorized |  -  |
|**500** | Internal Server Error |  -  |

[[Back to top]](#) [[Back to API list]](../README.md#documentation-for-api-endpoints) [[Back to Model list]](../README.md#documentation-for-models) [[Back to README]](../README.md)

# **getPagedHistoryActions**
> Array<FileActionInfo> getPagedHistoryActions()


### Example

```typescript
import {
    TowersApi,
    Configuration
} from './api';

const configuration = new Configuration();
const apiInstance = new TowersApi(configuration);

let page: number; //Page number (optional) (default to undefined)
let pageSize: number; //Number of items per page (optional) (default to undefined)

const { status, data } = await apiInstance.getPagedHistoryActions(
    page,
    pageSize
);
```

### Parameters

|Name | Type | Description  | Notes|
|------------- | ------------- | ------------- | -------------|
| **page** | [**number**] | Page number | (optional) defaults to undefined|
| **pageSize** | [**number**] | Number of items per page | (optional) defaults to undefined|


### Return type

**Array<FileActionInfo>**

### Authorization

No authorization required

### HTTP request headers

 - **Content-Type**: Not defined
 - **Accept**: application/json


### HTTP response details
| Status code | Description | Response headers |
|-------------|-------------|------------------|
|**200** | File Actions |  -  |
|**400** | Bad Request |  -  |
|**404** | Not Found |  -  |
|**500** | Internal Server Error |  -  |

[[Back to top]](#) [[Back to API list]](../README.md#documentation-for-api-endpoints) [[Back to Model list]](../README.md#documentation-for-models) [[Back to README]](../README.md)

# **getRemotes**
> Array<TowerInfo> getRemotes()


### Example

```typescript
import {
    TowersApi,
    Configuration
} from './api';

const configuration = new Configuration();
const apiInstance = new TowersApi(configuration);

const { status, data } = await apiInstance.getRemotes();
```

### Parameters
This endpoint does not have any parameters.


### Return type

**Array<TowerInfo>**

### Authorization

No authorization required

### HTTP request headers

 - **Content-Type**: Not defined
 - **Accept**: */*


### HTTP response details
| Status code | Description | Response headers |
|-------------|-------------|------------------|
|**200** | Tower Info |  -  |

[[Back to top]](#) [[Back to API list]](../README.md#documentation-for-api-endpoints) [[Back to Model list]](../README.md#documentation-for-models) [[Back to README]](../README.md)

# **getRestoreContents**
> { [key: string]: number; } getRestoreContents()


### Example

```typescript
import {
    TowersApi,
    Configuration
} from './api';

const configuration = new Configuration();
const apiInstance = new TowersApi(configuration);

const { status, data } = await apiInstance.getRestoreContents();
```

### Parameters
This endpoint does not have any parameters.


### Return type

**{ [key: string]: number; }**

### Authorization

No authorization required

### HTTP request headers

 - **Content-Type**: Not defined
 - **Accept**: application/json


### HTTP response details
| Status code | Description | Response headers |
|-------------|-------------|------------------|
|**200** | Sizes of the contents by content ID |  -  |
|**401** | Unauthorized |  -  |
|**500** | Internal Server Error |  -  |

[[Back to top]](#) [[Back to API list]](../README.md#documentation-for-api-endpoints) [[Back to Model list]](../README.md#documentation-for-models) [[Back to README]](../README.md)

# **getRunningTasks**
> Array<TaskInfo> getRunningTasks()


### Example

```typescript
import {
    TowersApi,
    Configuration
} from './api';

const configuration = new Configuration();
const apiInstance = new TowersApi(configuration);

let includeExited: boolean; //Include tasks that have already finished (still held in memory) (optional) (default to false)
let since: number; //Only return finished tasks that completed at or after this Unix epoch-ms cursor (incremental polling) (optional) (default to 0)

const { status, data } = await apiInstance.getRunningTasks(
    includeExited,
    since
);
```

### Parameters

|Name | Type | Description  | Notes|
|------------- | ------------- | ------------- | -------------|
| **includeExited** | [**boolean**] | Include tasks that have already finished (still held in memory) | (optional) defaults to false|
| **since** | [**number**] | Only return finished tasks that completed at or after this Unix epoch-ms cursor (incremental polling) | (optional) defaults to 0|


### Return type

**Array<TaskInfo>**

### Authorization

No authorization required

### HTTP request headers

 - **Content-Type**: Not defined
 - **Accept**: application/json


### HTTP response details
| Status code | Description | Response headers |
|-------------|-------------|------------------|
|**200** | Task Infos |  -  |

[[Back to top]](#) [[Back to API list]](../README.md#documentation-for-api-endpoints) [[Back to Model list]](../README.md#documentation-for-models) [[Back to README]](../README.md)

# **getServerHealthStatus**
> TowerHealth getServerHealthStatus()


### Example

```typescript
import {
    TowersApi,
    Configuration
} from './api';

const configuration = new Configuration();
const apiInstance = new TowersApi(configuration);

const { status, data } = await apiInstance.getServerHealthStatus();
```

### Parameters
This endpoint does not have any parameters.


### Return type

**TowerHealth**

### Authorization

No authorization required

### HTTP request headers

 - **Content-Type**: Not defined
 - **Accept**: application/json


### HTTP response details
| Status code | Description | Response headers |
|-------------|-------------|------------------|
|**200** | Health status |  -  |

[[Back to top]](#) [[Back to API list]](../README.md#documentation-for-api-endpoints) [[Back to Model list]](../README.md#documentation-for-models) [[Back to README]](../README.md)

# **getServerInfo**
> TowerInfo getServerInfo()


### Example

```typescript
import {
    TowersApi,
    Configuration
} from './api';

const configuration = new Configuration();
const apiInstance = new TowersApi(configuration);

const { status, data } = await apiInstance.getServerInfo();
```

### Parameters
This endpoint does not have any parameters.


### Return type

**TowerInfo**

### Authorization

No authorization required

### HTTP request headers

 - **Content-Type**: Not defined
 - **Accept**: application/json


### HTTP response details
| Status code | Description | Response headers |
|-------------|-------------|------------------|
|**200** | Server info |  -  |

[[Back to top]](#) [[Back to API list]](../README.md#documentation-for-api-endpoints) [[Back to Model list]](../README.md#documentation-for-models) [[Back to README]](../README.md)

# **initializeTower**
> TowerInfo initializeTower(request)


### Example

```typescript
import {
    TowersApi,
    Configuration,
    WlstructsInitServerParams
} from './api';

const configuration = new Configuration();
const apiInstance = new TowersApi(configuration);

let request: WlstructsInitServerParams; //Server initialization body

const { status, data } = await apiInstance.initializeTower(
    request
);
```

### Parameters

|Name | Type | Description  | Notes|
|------------- | ------------- | ------------- | -------------|
| **request** | **WlstructsInitServerParams**| Server initialization body | |


### Return type

**TowerInfo**

### Authorization

No authorization required

### HTTP request headers

 - **Content-Type**: Not defined
 - **Accept**: application/json


### HTTP response details
| Status code | Description | Response headers |
|-------------|-------------|------------------|
|**201** | New server info |  -  |
|**400** | Bad Request |  -  |
|**403** | Setup is only allowed from a private network |  -  |
|**404** | Not Found |  -  |
|**500** | Internal Server Error |  -  |

[[Back to top]](#) [[Back to API list]](../README.md#documentation-for-api-endpoints) [[Back to Model list]](../README.md#documentation-for-models) [[Back to README]](../README.md)

# **launchBackup**
> launchBackup()


### Example

```typescript
import {
    TowersApi,
    Configuration
} from './api';

const configuration = new Configuration();
const apiInstance = new TowersApi(configuration);

let serverID: string; //Server ID of a core to back up, or of a backup server to ask for a backup (default to undefined)
let role: 'core' | 'backup'; //What the server is for this one, if they back up each other (optional) (default to undefined)

const { status, data } = await apiInstance.launchBackup(
    serverID,
    role
);
```

### Parameters

|Name | Type | Description  | Notes|
|------------- | ------------- | ------------- | -------------|
| **serverID** | [**string**] | Server ID of a core to back up, or of a backup server to ask for a backup | defaults to undefined|
| **role** | [**&#39;core&#39; | &#39;backup&#39;**]**Array<&#39;core&#39; &#124; &#39;backup&#39;>** | What the server is for this one, if they back up each other | (optional) defaults to undefined|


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

[[Back to top]](#) [[Back to API list]](../README.md#documentation-for-api-endpoints) [[Back to Model list]](../README.md#documentation-for-models) [[Back to README]](../README.md)

# **resetTower**
> resetTower()


### Example

```typescript
import {
    TowersApi,
    Configuration
} from './api';

const configuration = new Configuration();
const apiInstance = new TowersApi(configuration);

const { status, data } = await apiInstance.resetTower();
```

### Parameters
This endpoint does not have any parameters.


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
|**202** | Accepted |  -  |
|**404** | Not Found |  -  |
|**500** | Internal Server Error |  -  |

[[Back to top]](#) [[Back to API list]](../README.md#documentation-for-api-endpoints) [[Back to Model list]](../README.md#documentation-for-models) [[Back to README]](../README.md)

# **restoreCore**
> restoreCore(request)


### Example

```typescript
import {
    TowersApi,
    Configuration,
    RestoreCoreParams
} from './api';

const configuration = new Configuration();
const apiInstance = new TowersApi(configuration);

let serverID: string; //Server ID of the core (default to undefined)
let request: RestoreCoreParams; //The new server

const { status, data } = await apiInstance.restoreCore(
    serverID,
    request
);
```

### Parameters

|Name | Type | Description  | Notes|
|------------- | ------------- | ------------- | -------------|
| **request** | **RestoreCoreParams**| The new server | |
| **serverID** | [**string**] | Server ID of the core | defaults to undefined|


### Return type

void (empty response body)

### Authorization

No authorization required

### HTTP request headers

 - **Content-Type**: application/json
 - **Accept**: Not defined


### HTTP response details
| Status code | Description | Response headers |
|-------------|-------------|------------------|
|**202** | Accepted |  -  |
|**400** | Bad Request |  -  |
|**401** | Unauthorized |  -  |
|**404** | Not Found |  -  |
|**500** | Internal Server Error |  -  |

[[Back to top]](#) [[Back to API list]](../README.md#documentation-for-api-endpoints) [[Back to Model list]](../README.md#documentation-for-models) [[Back to README]](../README.md)

# **saveRestoreContent**
> saveRestoreContent()

The body is the content.

### Example

```typescript
import {
    TowersApi,
    Configuration
} from './api';

const configuration = new Configuration();
const apiInstance = new TowersApi(configuration);

let contentID: string; //Content ID (default to undefined)

const { status, data } = await apiInstance.saveRestoreContent(
    contentID
);
```

### Parameters

|Name | Type | Description  | Notes|
|------------- | ------------- | ------------- | -------------|
| **contentID** | [**string**] | Content ID | defaults to undefined|


### Return type

void (empty response body)

### Authorization

No authorization required

### HTTP request headers

 - **Content-Type**: Not defined
 - **Accept**: */*


### HTTP response details
| Status code | Description | Response headers |
|-------------|-------------|------------------|
|**200** | OK |  -  |
|**401** | Unauthorized |  -  |
|**404** | The body has another content ID |  -  |
|**500** | Internal Server Error |  -  |

[[Back to top]](#) [[Back to API list]](../README.md#documentation-for-api-endpoints) [[Back to Model list]](../README.md#documentation-for-models) [[Back to README]](../README.md)

# **saveRestoreDocuments**
> saveRestoreDocuments()

The body has the documents by ID, as Extended JSON of MongoDB.

### Example

```typescript
import {
    TowersApi,
    Configuration
} from './api';

const configuration = new Configuration();
const apiInstance = new TowersApi(configuration);

let attempt: string; //ID of this attempt to restore the server (default to undefined)
let collection: string; //Collection of the documents (default to undefined)

const { status, data } = await apiInstance.saveRestoreDocuments(
    attempt,
    collection
);
```

### Parameters

|Name | Type | Description  | Notes|
|------------- | ------------- | ------------- | -------------|
| **attempt** | [**string**] | ID of this attempt to restore the server | defaults to undefined|
| **collection** | [**string**] | Collection of the documents | defaults to undefined|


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
|**400** | Bad Request |  -  |
|**401** | Unauthorized |  -  |
|**500** | Internal Server Error |  -  |

[[Back to top]](#) [[Back to API list]](../README.md#documentation-for-api-endpoints) [[Back to Model list]](../README.md#documentation-for-models) [[Back to README]](../README.md)

# **startRestore**
> string startRestore()


### Example

```typescript
import {
    TowersApi,
    Configuration
} from './api';

const configuration = new Configuration();
const apiInstance = new TowersApi(configuration);

const { status, data } = await apiInstance.startRestore();
```

### Parameters
This endpoint does not have any parameters.


### Return type

**string**

### Authorization

No authorization required

### HTTP request headers

 - **Content-Type**: Not defined
 - **Accept**: text/plain


### HTTP response details
| Status code | Description | Response headers |
|-------------|-------------|------------------|
|**201** | One-time code for the backup server |  -  |
|**403** | Setup is only allowed from a private network |  -  |
|**409** | The server has data, or a restore has already started |  -  |
|**500** | Internal Server Error |  -  |

[[Back to top]](#) [[Back to API list]](../README.md#documentation-for-api-endpoints) [[Back to Model list]](../README.md#documentation-for-models) [[Back to README]](../README.md)

