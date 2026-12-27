# \TowersAPI

All URIs are relative to *http://localhost:8080/api/v1*

Method | HTTP request | Description
------------- | ------------- | -------------
[**CreateRemote**](TowersAPI.md#CreateRemote) | **Post** /tower/remote | Create a new remote, and start a backup of a new core
[**DeleteRemote**](TowersAPI.md#DeleteRemote) | **Delete** /tower/{serverID} | Delete a remote
[**EnableTraceLogging**](TowersAPI.md#EnableTraceLogging) | **Post** /tower/trace | Enable trace logging
[**FinishRestore**](TowersAPI.md#FinishRestore) | **Post** /tower/restore/{attempt}/finish | Turn the new server into the lost one
[**FlushCache**](TowersAPI.md#FlushCache) | **Delete** /tower/cache | Flush Cache
[**GetBackupChanges**](TowersAPI.md#GetBackupChanges) | **Get** /tower/backup/changes | Get the IDs of the documents that a backup of this server needs
[**GetBackupContent**](TowersAPI.md#GetBackupContent) | **Get** /tower/backup/content/{contentID} | Download a content of this server for a backup, also of a deleted file
[**GetBackupDocuments**](TowersAPI.md#GetBackupDocuments) | **Post** /tower/backup/documents | Get documents of this server for a backup, including password hashes and API keys
[**GetPagedHistoryActions**](TowersAPI.md#GetPagedHistoryActions) | **Get** /tower/history | Get a page of file actions
[**GetRemotes**](TowersAPI.md#GetRemotes) | **Get** /tower | Get all remotes
[**GetRestoreContents**](TowersAPI.md#GetRestoreContents) | **Get** /tower/restore/contents | Get the contents that a restore does not have to send any more
[**GetRunningTasks**](TowersAPI.md#GetRunningTasks) | **Get** /tower/tasks | Get Running Tasks
[**GetServerHealthStatus**](TowersAPI.md#GetServerHealthStatus) | **Get** /health | Get server health status
[**GetServerInfo**](TowersAPI.md#GetServerInfo) | **Get** /info | Get server info
[**InitializeTower**](TowersAPI.md#InitializeTower) | **Post** /tower/init | Initialize the target server
[**LaunchBackup**](TowersAPI.md#LaunchBackup) | **Post** /tower/{serverID}/backup | Launch backup on a tower
[**ResetTower**](TowersAPI.md#ResetTower) | **Post** /tower/reset | Reset tower
[**RestoreCore**](TowersAPI.md#RestoreCore) | **Post** /tower/{serverID}/restore | Restore a core from its backup on a new server
[**SaveRestoreContent**](TowersAPI.md#SaveRestoreContent) | **Put** /tower/restore/contents/{contentID} | Send a content of the lost server to the new one
[**SaveRestoreDocuments**](TowersAPI.md#SaveRestoreDocuments) | **Put** /tower/restore/{attempt}/documents/{collection} | Send documents of the lost server to the new one
[**StartRestore**](TowersAPI.md#StartRestore) | **Post** /tower/restore | Make a blank server wait for a restore



## CreateRemote

> TowerInfo CreateRemote(ctx).Request(request).Execute()

Create a new remote, and start a backup of a new core

### Example

```go
package main

import (
	"context"
	"fmt"
	"os"
	openapiclient "github.com/ethanrous/weblens/api"
)

func main() {
	request := *openapiclient.NewNewServerParams() // NewServerParams | New Server Params

	configuration := openapiclient.NewConfiguration()
	apiClient := openapiclient.NewAPIClient(configuration)
	resp, r, err := apiClient.TowersAPI.CreateRemote(context.Background()).Request(request).Execute()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error when calling `TowersAPI.CreateRemote``: %v\n", err)
		fmt.Fprintf(os.Stderr, "Full HTTP response: %v\n", r)
	}
	// response from `CreateRemote`: TowerInfo
	fmt.Fprintf(os.Stdout, "Response from `TowersAPI.CreateRemote`: %v\n", resp)
}
```

### Path Parameters



### Other Parameters

Other parameters are passed through a pointer to a apiCreateRemoteRequest struct via the builder pattern


Name | Type | Description  | Notes
------------- | ------------- | ------------- | -------------
 **request** | [**NewServerParams**](NewServerParams.md) | New Server Params | 

### Return type

[**TowerInfo**](TowerInfo.md)

### Authorization

No authorization required

### HTTP request headers

- **Content-Type**: Not defined
- **Accept**: */*

[[Back to top]](#) [[Back to API list]](../README.md#documentation-for-api-endpoints)
[[Back to Model list]](../README.md#documentation-for-models)
[[Back to README]](../README.md)


## DeleteRemote

> DeleteRemote(ctx, serverID).Role(role).Execute()

Delete a remote

### Example

```go
package main

import (
	"context"
	"fmt"
	"os"
	openapiclient "github.com/ethanrous/weblens/api"
)

func main() {
	serverID := "serverID_example" // string | Server ID to delete
	role := "role_example" // string | What the server is for this one, if they back up each other (optional)

	configuration := openapiclient.NewConfiguration()
	apiClient := openapiclient.NewAPIClient(configuration)
	r, err := apiClient.TowersAPI.DeleteRemote(context.Background(), serverID).Role(role).Execute()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error when calling `TowersAPI.DeleteRemote``: %v\n", err)
		fmt.Fprintf(os.Stderr, "Full HTTP response: %v\n", r)
	}
}
```

### Path Parameters


Name | Type | Description  | Notes
------------- | ------------- | ------------- | -------------
**ctx** | **context.Context** | context for authentication, logging, cancellation, deadlines, tracing, etc.
**serverID** | **string** | Server ID to delete | 

### Other Parameters

Other parameters are passed through a pointer to a apiDeleteRemoteRequest struct via the builder pattern


Name | Type | Description  | Notes
------------- | ------------- | ------------- | -------------

 **role** | **string** | What the server is for this one, if they back up each other | 

### Return type

 (empty response body)

### Authorization

No authorization required

### HTTP request headers

- **Content-Type**: Not defined
- **Accept**: Not defined

[[Back to top]](#) [[Back to API list]](../README.md#documentation-for-api-endpoints)
[[Back to Model list]](../README.md#documentation-for-models)
[[Back to README]](../README.md)


## EnableTraceLogging

> EnableTraceLogging(ctx).Execute()

Enable trace logging

### Example

```go
package main

import (
	"context"
	"fmt"
	"os"
	openapiclient "github.com/ethanrous/weblens/api"
)

func main() {

	configuration := openapiclient.NewConfiguration()
	apiClient := openapiclient.NewAPIClient(configuration)
	r, err := apiClient.TowersAPI.EnableTraceLogging(context.Background()).Execute()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error when calling `TowersAPI.EnableTraceLogging``: %v\n", err)
		fmt.Fprintf(os.Stderr, "Full HTTP response: %v\n", r)
	}
}
```

### Path Parameters

This endpoint does not need any parameter.

### Other Parameters

Other parameters are passed through a pointer to a apiEnableTraceLoggingRequest struct via the builder pattern


### Return type

 (empty response body)

### Authorization

No authorization required

### HTTP request headers

- **Content-Type**: Not defined
- **Accept**: Not defined

[[Back to top]](#) [[Back to API list]](../README.md#documentation-for-api-endpoints)
[[Back to Model list]](../README.md#documentation-for-models)
[[Back to README]](../README.md)


## FinishRestore

> []string FinishRestore(ctx, attempt).Execute()

Turn the new server into the lost one

### Example

```go
package main

import (
	"context"
	"fmt"
	"os"
	openapiclient "github.com/ethanrous/weblens/api"
)

func main() {
	attempt := "attempt_example" // string | ID of the attempt that sent the documents

	configuration := openapiclient.NewConfiguration()
	apiClient := openapiclient.NewAPIClient(configuration)
	resp, r, err := apiClient.TowersAPI.FinishRestore(context.Background(), attempt).Execute()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error when calling `TowersAPI.FinishRestore``: %v\n", err)
		fmt.Fprintf(os.Stderr, "Full HTTP response: %v\n", r)
	}
	// response from `FinishRestore`: []string
	fmt.Fprintf(os.Stdout, "Response from `TowersAPI.FinishRestore`: %v\n", resp)
}
```

### Path Parameters


Name | Type | Description  | Notes
------------- | ------------- | ------------- | -------------
**ctx** | **context.Context** | context for authentication, logging, cancellation, deadlines, tracing, etc.
**attempt** | **string** | ID of the attempt that sent the documents | 

### Other Parameters

Other parameters are passed through a pointer to a apiFinishRestoreRequest struct via the builder pattern


Name | Type | Description  | Notes
------------- | ------------- | ------------- | -------------


### Return type

**[]string**

### Authorization

No authorization required

### HTTP request headers

- **Content-Type**: Not defined
- **Accept**: application/json

[[Back to top]](#) [[Back to API list]](../README.md#documentation-for-api-endpoints)
[[Back to Model list]](../README.md#documentation-for-models)
[[Back to README]](../README.md)


## FlushCache

> WLResponseInfo FlushCache(ctx).Execute()

Flush Cache

### Example

```go
package main

import (
	"context"
	"fmt"
	"os"
	openapiclient "github.com/ethanrous/weblens/api"
)

func main() {

	configuration := openapiclient.NewConfiguration()
	apiClient := openapiclient.NewAPIClient(configuration)
	resp, r, err := apiClient.TowersAPI.FlushCache(context.Background()).Execute()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error when calling `TowersAPI.FlushCache``: %v\n", err)
		fmt.Fprintf(os.Stderr, "Full HTTP response: %v\n", r)
	}
	// response from `FlushCache`: WLResponseInfo
	fmt.Fprintf(os.Stdout, "Response from `TowersAPI.FlushCache`: %v\n", resp)
}
```

### Path Parameters

This endpoint does not need any parameter.

### Other Parameters

Other parameters are passed through a pointer to a apiFlushCacheRequest struct via the builder pattern


### Return type

[**WLResponseInfo**](WLResponseInfo.md)

### Authorization

No authorization required

### HTTP request headers

- **Content-Type**: Not defined
- **Accept**: application/json

[[Back to top]](#) [[Back to API list]](../README.md#documentation-for-api-endpoints)
[[Back to Model list]](../README.md#documentation-for-models)
[[Back to README]](../README.md)


## GetBackupChanges

> BackupChanges GetBackupChanges(ctx).Collections(collections).Position(position).Execute()

Get the IDs of the documents that a backup of this server needs

### Example

```go
package main

import (
	"context"
	"fmt"
	"os"
	openapiclient "github.com/ethanrous/weblens/api"
)

func main() {
	collections := []string{"Inner_example"} // []string | Collections that the backup server knows
	position := "position_example" // string | Position from the last backup (optional)

	configuration := openapiclient.NewConfiguration()
	apiClient := openapiclient.NewAPIClient(configuration)
	resp, r, err := apiClient.TowersAPI.GetBackupChanges(context.Background()).Collections(collections).Position(position).Execute()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error when calling `TowersAPI.GetBackupChanges``: %v\n", err)
		fmt.Fprintf(os.Stderr, "Full HTTP response: %v\n", r)
	}
	// response from `GetBackupChanges`: BackupChanges
	fmt.Fprintf(os.Stdout, "Response from `TowersAPI.GetBackupChanges`: %v\n", resp)
}
```

### Path Parameters



### Other Parameters

Other parameters are passed through a pointer to a apiGetBackupChangesRequest struct via the builder pattern


Name | Type | Description  | Notes
------------- | ------------- | ------------- | -------------
 **collections** | **[]string** | Collections that the backup server knows | 
 **position** | **string** | Position from the last backup | 

### Return type

[**BackupChanges**](BackupChanges.md)

### Authorization

No authorization required

### HTTP request headers

- **Content-Type**: Not defined
- **Accept**: application/json

[[Back to top]](#) [[Back to API list]](../README.md#documentation-for-api-endpoints)
[[Back to Model list]](../README.md#documentation-for-models)
[[Back to README]](../README.md)


## GetBackupContent

> string GetBackupContent(ctx, contentID).Execute()

Download a content of this server for a backup, also of a deleted file

### Example

```go
package main

import (
	"context"
	"fmt"
	"os"
	openapiclient "github.com/ethanrous/weblens/api"
)

func main() {
	contentID := "contentID_example" // string | Content ID

	configuration := openapiclient.NewConfiguration()
	apiClient := openapiclient.NewAPIClient(configuration)
	resp, r, err := apiClient.TowersAPI.GetBackupContent(context.Background(), contentID).Execute()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error when calling `TowersAPI.GetBackupContent``: %v\n", err)
		fmt.Fprintf(os.Stderr, "Full HTTP response: %v\n", r)
	}
	// response from `GetBackupContent`: string
	fmt.Fprintf(os.Stdout, "Response from `TowersAPI.GetBackupContent`: %v\n", resp)
}
```

### Path Parameters


Name | Type | Description  | Notes
------------- | ------------- | ------------- | -------------
**ctx** | **context.Context** | context for authentication, logging, cancellation, deadlines, tracing, etc.
**contentID** | **string** | Content ID | 

### Other Parameters

Other parameters are passed through a pointer to a apiGetBackupContentRequest struct via the builder pattern


Name | Type | Description  | Notes
------------- | ------------- | ------------- | -------------


### Return type

**string**

### Authorization

No authorization required

### HTTP request headers

- **Content-Type**: Not defined
- **Accept**: application/octet-stream

[[Back to top]](#) [[Back to API list]](../README.md#documentation-for-api-endpoints)
[[Back to Model list]](../README.md#documentation-for-models)
[[Back to README]](../README.md)


## GetBackupDocuments

> map[string]interface{} GetBackupDocuments(ctx).Request(request).Execute()

Get documents of this server for a backup, including password hashes and API keys

### Example

```go
package main

import (
	"context"
	"fmt"
	"os"
	openapiclient "github.com/ethanrous/weblens/api"
)

func main() {
	request := *openapiclient.NewBackupDocumentsParams("Collection_example", []string{"Ids_example"}) // BackupDocumentsParams | Collection and IDs of the documents

	configuration := openapiclient.NewConfiguration()
	apiClient := openapiclient.NewAPIClient(configuration)
	resp, r, err := apiClient.TowersAPI.GetBackupDocuments(context.Background()).Request(request).Execute()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error when calling `TowersAPI.GetBackupDocuments``: %v\n", err)
		fmt.Fprintf(os.Stderr, "Full HTTP response: %v\n", r)
	}
	// response from `GetBackupDocuments`: map[string]interface{}
	fmt.Fprintf(os.Stdout, "Response from `TowersAPI.GetBackupDocuments`: %v\n", resp)
}
```

### Path Parameters



### Other Parameters

Other parameters are passed through a pointer to a apiGetBackupDocumentsRequest struct via the builder pattern


Name | Type | Description  | Notes
------------- | ------------- | ------------- | -------------
 **request** | [**BackupDocumentsParams**](BackupDocumentsParams.md) | Collection and IDs of the documents | 

### Return type

**map[string]interface{}**

### Authorization

No authorization required

### HTTP request headers

- **Content-Type**: Not defined
- **Accept**: application/json

[[Back to top]](#) [[Back to API list]](../README.md#documentation-for-api-endpoints)
[[Back to Model list]](../README.md#documentation-for-models)
[[Back to README]](../README.md)


## GetPagedHistoryActions

> []FileActionInfo GetPagedHistoryActions(ctx).Page(page).PageSize(pageSize).Execute()

Get a page of file actions

### Example

```go
package main

import (
	"context"
	"fmt"
	"os"
	openapiclient "github.com/ethanrous/weblens/api"
)

func main() {
	page := int32(56) // int32 | Page number (optional)
	pageSize := int32(56) // int32 | Number of items per page (optional)

	configuration := openapiclient.NewConfiguration()
	apiClient := openapiclient.NewAPIClient(configuration)
	resp, r, err := apiClient.TowersAPI.GetPagedHistoryActions(context.Background()).Page(page).PageSize(pageSize).Execute()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error when calling `TowersAPI.GetPagedHistoryActions``: %v\n", err)
		fmt.Fprintf(os.Stderr, "Full HTTP response: %v\n", r)
	}
	// response from `GetPagedHistoryActions`: []FileActionInfo
	fmt.Fprintf(os.Stdout, "Response from `TowersAPI.GetPagedHistoryActions`: %v\n", resp)
}
```

### Path Parameters



### Other Parameters

Other parameters are passed through a pointer to a apiGetPagedHistoryActionsRequest struct via the builder pattern


Name | Type | Description  | Notes
------------- | ------------- | ------------- | -------------
 **page** | **int32** | Page number | 
 **pageSize** | **int32** | Number of items per page | 

### Return type

[**[]FileActionInfo**](FileActionInfo.md)

### Authorization

No authorization required

### HTTP request headers

- **Content-Type**: Not defined
- **Accept**: application/json

[[Back to top]](#) [[Back to API list]](../README.md#documentation-for-api-endpoints)
[[Back to Model list]](../README.md#documentation-for-models)
[[Back to README]](../README.md)


## GetRemotes

> []TowerInfo GetRemotes(ctx).Execute()

Get all remotes

### Example

```go
package main

import (
	"context"
	"fmt"
	"os"
	openapiclient "github.com/ethanrous/weblens/api"
)

func main() {

	configuration := openapiclient.NewConfiguration()
	apiClient := openapiclient.NewAPIClient(configuration)
	resp, r, err := apiClient.TowersAPI.GetRemotes(context.Background()).Execute()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error when calling `TowersAPI.GetRemotes``: %v\n", err)
		fmt.Fprintf(os.Stderr, "Full HTTP response: %v\n", r)
	}
	// response from `GetRemotes`: []TowerInfo
	fmt.Fprintf(os.Stdout, "Response from `TowersAPI.GetRemotes`: %v\n", resp)
}
```

### Path Parameters

This endpoint does not need any parameter.

### Other Parameters

Other parameters are passed through a pointer to a apiGetRemotesRequest struct via the builder pattern


### Return type

[**[]TowerInfo**](TowerInfo.md)

### Authorization

No authorization required

### HTTP request headers

- **Content-Type**: Not defined
- **Accept**: */*

[[Back to top]](#) [[Back to API list]](../README.md#documentation-for-api-endpoints)
[[Back to Model list]](../README.md#documentation-for-models)
[[Back to README]](../README.md)


## GetRestoreContents

> map[string]int64 GetRestoreContents(ctx).Execute()

Get the contents that a restore does not have to send any more

### Example

```go
package main

import (
	"context"
	"fmt"
	"os"
	openapiclient "github.com/ethanrous/weblens/api"
)

func main() {

	configuration := openapiclient.NewConfiguration()
	apiClient := openapiclient.NewAPIClient(configuration)
	resp, r, err := apiClient.TowersAPI.GetRestoreContents(context.Background()).Execute()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error when calling `TowersAPI.GetRestoreContents``: %v\n", err)
		fmt.Fprintf(os.Stderr, "Full HTTP response: %v\n", r)
	}
	// response from `GetRestoreContents`: map[string]int64
	fmt.Fprintf(os.Stdout, "Response from `TowersAPI.GetRestoreContents`: %v\n", resp)
}
```

### Path Parameters

This endpoint does not need any parameter.

### Other Parameters

Other parameters are passed through a pointer to a apiGetRestoreContentsRequest struct via the builder pattern


### Return type

**map[string]int64**

### Authorization

No authorization required

### HTTP request headers

- **Content-Type**: Not defined
- **Accept**: application/json

[[Back to top]](#) [[Back to API list]](../README.md#documentation-for-api-endpoints)
[[Back to Model list]](../README.md#documentation-for-models)
[[Back to README]](../README.md)


## GetRunningTasks

> []TaskInfo GetRunningTasks(ctx).IncludeExited(includeExited).Since(since).Execute()

Get Running Tasks

### Example

```go
package main

import (
	"context"
	"fmt"
	"os"
	openapiclient "github.com/ethanrous/weblens/api"
)

func main() {
	includeExited := true // bool | Include tasks that have already finished (still held in memory) (optional) (default to false)
	since := int64(789) // int64 | Only return finished tasks that completed at or after this Unix epoch-ms cursor (incremental polling) (optional) (default to 0)

	configuration := openapiclient.NewConfiguration()
	apiClient := openapiclient.NewAPIClient(configuration)
	resp, r, err := apiClient.TowersAPI.GetRunningTasks(context.Background()).IncludeExited(includeExited).Since(since).Execute()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error when calling `TowersAPI.GetRunningTasks``: %v\n", err)
		fmt.Fprintf(os.Stderr, "Full HTTP response: %v\n", r)
	}
	// response from `GetRunningTasks`: []TaskInfo
	fmt.Fprintf(os.Stdout, "Response from `TowersAPI.GetRunningTasks`: %v\n", resp)
}
```

### Path Parameters



### Other Parameters

Other parameters are passed through a pointer to a apiGetRunningTasksRequest struct via the builder pattern


Name | Type | Description  | Notes
------------- | ------------- | ------------- | -------------
 **includeExited** | **bool** | Include tasks that have already finished (still held in memory) | [default to false]
 **since** | **int64** | Only return finished tasks that completed at or after this Unix epoch-ms cursor (incremental polling) | [default to 0]

### Return type

[**[]TaskInfo**](TaskInfo.md)

### Authorization

No authorization required

### HTTP request headers

- **Content-Type**: Not defined
- **Accept**: application/json

[[Back to top]](#) [[Back to API list]](../README.md#documentation-for-api-endpoints)
[[Back to Model list]](../README.md#documentation-for-models)
[[Back to README]](../README.md)


## GetServerHealthStatus

> TowerHealth GetServerHealthStatus(ctx).Execute()

Get server health status

### Example

```go
package main

import (
	"context"
	"fmt"
	"os"
	openapiclient "github.com/ethanrous/weblens/api"
)

func main() {

	configuration := openapiclient.NewConfiguration()
	apiClient := openapiclient.NewAPIClient(configuration)
	resp, r, err := apiClient.TowersAPI.GetServerHealthStatus(context.Background()).Execute()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error when calling `TowersAPI.GetServerHealthStatus``: %v\n", err)
		fmt.Fprintf(os.Stderr, "Full HTTP response: %v\n", r)
	}
	// response from `GetServerHealthStatus`: TowerHealth
	fmt.Fprintf(os.Stdout, "Response from `TowersAPI.GetServerHealthStatus`: %v\n", resp)
}
```

### Path Parameters

This endpoint does not need any parameter.

### Other Parameters

Other parameters are passed through a pointer to a apiGetServerHealthStatusRequest struct via the builder pattern


### Return type

[**TowerHealth**](TowerHealth.md)

### Authorization

No authorization required

### HTTP request headers

- **Content-Type**: Not defined
- **Accept**: application/json

[[Back to top]](#) [[Back to API list]](../README.md#documentation-for-api-endpoints)
[[Back to Model list]](../README.md#documentation-for-models)
[[Back to README]](../README.md)


## GetServerInfo

> TowerInfo GetServerInfo(ctx).Execute()

Get server info

### Example

```go
package main

import (
	"context"
	"fmt"
	"os"
	openapiclient "github.com/ethanrous/weblens/api"
)

func main() {

	configuration := openapiclient.NewConfiguration()
	apiClient := openapiclient.NewAPIClient(configuration)
	resp, r, err := apiClient.TowersAPI.GetServerInfo(context.Background()).Execute()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error when calling `TowersAPI.GetServerInfo``: %v\n", err)
		fmt.Fprintf(os.Stderr, "Full HTTP response: %v\n", r)
	}
	// response from `GetServerInfo`: TowerInfo
	fmt.Fprintf(os.Stdout, "Response from `TowersAPI.GetServerInfo`: %v\n", resp)
}
```

### Path Parameters

This endpoint does not need any parameter.

### Other Parameters

Other parameters are passed through a pointer to a apiGetServerInfoRequest struct via the builder pattern


### Return type

[**TowerInfo**](TowerInfo.md)

### Authorization

No authorization required

### HTTP request headers

- **Content-Type**: Not defined
- **Accept**: application/json

[[Back to top]](#) [[Back to API list]](../README.md#documentation-for-api-endpoints)
[[Back to Model list]](../README.md#documentation-for-models)
[[Back to README]](../README.md)


## InitializeTower

> TowerInfo InitializeTower(ctx).Request(request).Execute()

Initialize the target server

### Example

```go
package main

import (
	"context"
	"fmt"
	"os"
	openapiclient "github.com/ethanrous/weblens/api"
)

func main() {
	request := *openapiclient.NewWlstructsInitServerParams("Name_example", "Password_example", "Username_example") // WlstructsInitServerParams | Server initialization body

	configuration := openapiclient.NewConfiguration()
	apiClient := openapiclient.NewAPIClient(configuration)
	resp, r, err := apiClient.TowersAPI.InitializeTower(context.Background()).Request(request).Execute()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error when calling `TowersAPI.InitializeTower``: %v\n", err)
		fmt.Fprintf(os.Stderr, "Full HTTP response: %v\n", r)
	}
	// response from `InitializeTower`: TowerInfo
	fmt.Fprintf(os.Stdout, "Response from `TowersAPI.InitializeTower`: %v\n", resp)
}
```

### Path Parameters



### Other Parameters

Other parameters are passed through a pointer to a apiInitializeTowerRequest struct via the builder pattern


Name | Type | Description  | Notes
------------- | ------------- | ------------- | -------------
 **request** | [**WlstructsInitServerParams**](WlstructsInitServerParams.md) | Server initialization body | 

### Return type

[**TowerInfo**](TowerInfo.md)

### Authorization

No authorization required

### HTTP request headers

- **Content-Type**: Not defined
- **Accept**: application/json

[[Back to top]](#) [[Back to API list]](../README.md#documentation-for-api-endpoints)
[[Back to Model list]](../README.md#documentation-for-models)
[[Back to README]](../README.md)


## LaunchBackup

> LaunchBackup(ctx, serverID).Role(role).Execute()

Launch backup on a tower

### Example

```go
package main

import (
	"context"
	"fmt"
	"os"
	openapiclient "github.com/ethanrous/weblens/api"
)

func main() {
	serverID := "serverID_example" // string | Server ID of a core to back up, or of a backup server to ask for a backup
	role := "role_example" // string | What the server is for this one, if they back up each other (optional)

	configuration := openapiclient.NewConfiguration()
	apiClient := openapiclient.NewAPIClient(configuration)
	r, err := apiClient.TowersAPI.LaunchBackup(context.Background(), serverID).Role(role).Execute()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error when calling `TowersAPI.LaunchBackup``: %v\n", err)
		fmt.Fprintf(os.Stderr, "Full HTTP response: %v\n", r)
	}
}
```

### Path Parameters


Name | Type | Description  | Notes
------------- | ------------- | ------------- | -------------
**ctx** | **context.Context** | context for authentication, logging, cancellation, deadlines, tracing, etc.
**serverID** | **string** | Server ID of a core to back up, or of a backup server to ask for a backup | 

### Other Parameters

Other parameters are passed through a pointer to a apiLaunchBackupRequest struct via the builder pattern


Name | Type | Description  | Notes
------------- | ------------- | ------------- | -------------

 **role** | **string** | What the server is for this one, if they back up each other | 

### Return type

 (empty response body)

### Authorization

No authorization required

### HTTP request headers

- **Content-Type**: Not defined
- **Accept**: Not defined

[[Back to top]](#) [[Back to API list]](../README.md#documentation-for-api-endpoints)
[[Back to Model list]](../README.md#documentation-for-models)
[[Back to README]](../README.md)


## ResetTower

> ResetTower(ctx).Execute()

Reset tower

### Example

```go
package main

import (
	"context"
	"fmt"
	"os"
	openapiclient "github.com/ethanrous/weblens/api"
)

func main() {

	configuration := openapiclient.NewConfiguration()
	apiClient := openapiclient.NewAPIClient(configuration)
	r, err := apiClient.TowersAPI.ResetTower(context.Background()).Execute()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error when calling `TowersAPI.ResetTower``: %v\n", err)
		fmt.Fprintf(os.Stderr, "Full HTTP response: %v\n", r)
	}
}
```

### Path Parameters

This endpoint does not need any parameter.

### Other Parameters

Other parameters are passed through a pointer to a apiResetTowerRequest struct via the builder pattern


### Return type

 (empty response body)

### Authorization

No authorization required

### HTTP request headers

- **Content-Type**: Not defined
- **Accept**: Not defined

[[Back to top]](#) [[Back to API list]](../README.md#documentation-for-api-endpoints)
[[Back to Model list]](../README.md#documentation-for-models)
[[Back to README]](../README.md)


## RestoreCore

> RestoreCore(ctx, serverID).Request(request).Execute()

Restore a core from its backup on a new server

### Example

```go
package main

import (
	"context"
	"fmt"
	"os"
	openapiclient "github.com/ethanrous/weblens/api"
)

func main() {
	serverID := "serverID_example" // string | Server ID of the core
	request := *openapiclient.NewRestoreCoreParams("Address_example", "Code_example") // RestoreCoreParams | The new server

	configuration := openapiclient.NewConfiguration()
	apiClient := openapiclient.NewAPIClient(configuration)
	r, err := apiClient.TowersAPI.RestoreCore(context.Background(), serverID).Request(request).Execute()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error when calling `TowersAPI.RestoreCore``: %v\n", err)
		fmt.Fprintf(os.Stderr, "Full HTTP response: %v\n", r)
	}
}
```

### Path Parameters


Name | Type | Description  | Notes
------------- | ------------- | ------------- | -------------
**ctx** | **context.Context** | context for authentication, logging, cancellation, deadlines, tracing, etc.
**serverID** | **string** | Server ID of the core | 

### Other Parameters

Other parameters are passed through a pointer to a apiRestoreCoreRequest struct via the builder pattern


Name | Type | Description  | Notes
------------- | ------------- | ------------- | -------------

 **request** | [**RestoreCoreParams**](RestoreCoreParams.md) | The new server | 

### Return type

 (empty response body)

### Authorization

No authorization required

### HTTP request headers

- **Content-Type**: application/json
- **Accept**: Not defined

[[Back to top]](#) [[Back to API list]](../README.md#documentation-for-api-endpoints)
[[Back to Model list]](../README.md#documentation-for-models)
[[Back to README]](../README.md)


## SaveRestoreContent

> SaveRestoreContent(ctx, contentID).Execute()

Send a content of the lost server to the new one



### Example

```go
package main

import (
	"context"
	"fmt"
	"os"
	openapiclient "github.com/ethanrous/weblens/api"
)

func main() {
	contentID := "contentID_example" // string | Content ID

	configuration := openapiclient.NewConfiguration()
	apiClient := openapiclient.NewAPIClient(configuration)
	r, err := apiClient.TowersAPI.SaveRestoreContent(context.Background(), contentID).Execute()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error when calling `TowersAPI.SaveRestoreContent``: %v\n", err)
		fmt.Fprintf(os.Stderr, "Full HTTP response: %v\n", r)
	}
}
```

### Path Parameters


Name | Type | Description  | Notes
------------- | ------------- | ------------- | -------------
**ctx** | **context.Context** | context for authentication, logging, cancellation, deadlines, tracing, etc.
**contentID** | **string** | Content ID | 

### Other Parameters

Other parameters are passed through a pointer to a apiSaveRestoreContentRequest struct via the builder pattern


Name | Type | Description  | Notes
------------- | ------------- | ------------- | -------------


### Return type

 (empty response body)

### Authorization

No authorization required

### HTTP request headers

- **Content-Type**: Not defined
- **Accept**: */*

[[Back to top]](#) [[Back to API list]](../README.md#documentation-for-api-endpoints)
[[Back to Model list]](../README.md#documentation-for-models)
[[Back to README]](../README.md)


## SaveRestoreDocuments

> SaveRestoreDocuments(ctx, attempt, collection).Execute()

Send documents of the lost server to the new one



### Example

```go
package main

import (
	"context"
	"fmt"
	"os"
	openapiclient "github.com/ethanrous/weblens/api"
)

func main() {
	attempt := "attempt_example" // string | ID of this attempt to restore the server
	collection := "collection_example" // string | Collection of the documents

	configuration := openapiclient.NewConfiguration()
	apiClient := openapiclient.NewAPIClient(configuration)
	r, err := apiClient.TowersAPI.SaveRestoreDocuments(context.Background(), attempt, collection).Execute()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error when calling `TowersAPI.SaveRestoreDocuments``: %v\n", err)
		fmt.Fprintf(os.Stderr, "Full HTTP response: %v\n", r)
	}
}
```

### Path Parameters


Name | Type | Description  | Notes
------------- | ------------- | ------------- | -------------
**ctx** | **context.Context** | context for authentication, logging, cancellation, deadlines, tracing, etc.
**attempt** | **string** | ID of this attempt to restore the server | 
**collection** | **string** | Collection of the documents | 

### Other Parameters

Other parameters are passed through a pointer to a apiSaveRestoreDocumentsRequest struct via the builder pattern


Name | Type | Description  | Notes
------------- | ------------- | ------------- | -------------



### Return type

 (empty response body)

### Authorization

No authorization required

### HTTP request headers

- **Content-Type**: Not defined
- **Accept**: Not defined

[[Back to top]](#) [[Back to API list]](../README.md#documentation-for-api-endpoints)
[[Back to Model list]](../README.md#documentation-for-models)
[[Back to README]](../README.md)


## StartRestore

> string StartRestore(ctx).Execute()

Make a blank server wait for a restore

### Example

```go
package main

import (
	"context"
	"fmt"
	"os"
	openapiclient "github.com/ethanrous/weblens/api"
)

func main() {

	configuration := openapiclient.NewConfiguration()
	apiClient := openapiclient.NewAPIClient(configuration)
	resp, r, err := apiClient.TowersAPI.StartRestore(context.Background()).Execute()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error when calling `TowersAPI.StartRestore``: %v\n", err)
		fmt.Fprintf(os.Stderr, "Full HTTP response: %v\n", r)
	}
	// response from `StartRestore`: string
	fmt.Fprintf(os.Stdout, "Response from `TowersAPI.StartRestore`: %v\n", resp)
}
```

### Path Parameters

This endpoint does not need any parameter.

### Other Parameters

Other parameters are passed through a pointer to a apiStartRestoreRequest struct via the builder pattern


### Return type

**string**

### Authorization

No authorization required

### HTTP request headers

- **Content-Type**: Not defined
- **Accept**: text/plain

[[Back to top]](#) [[Back to API list]](../README.md#documentation-for-api-endpoints)
[[Back to Model list]](../README.md#documentation-for-models)
[[Back to README]](../README.md)

