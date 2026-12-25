# BackupInfo


## Properties

Name | Type | Description | Notes
------------ | ------------- | ------------- | -------------
**actionCount** | **number** | ActionCount is the number of actions in the whole history of the core, even when FileHistory is only a part of it. | [optional] [default to undefined]
**fileHistory** | [**Array&lt;FileActionInfo&gt;**](FileActionInfo.md) |  | [optional] [default to undefined]
**instances** | [**Array&lt;TowerInfo&gt;**](TowerInfo.md) |  | [optional] [default to undefined]
**tokens** | [**Array&lt;TokenInfo&gt;**](TokenInfo.md) |  | [optional] [default to undefined]
**users** | [**Array&lt;UserInfoArchive&gt;**](UserInfoArchive.md) |  | [optional] [default to undefined]

## Example

```typescript
import { BackupInfo } from './api';

const instance: BackupInfo = {
    actionCount,
    fileHistory,
    instances,
    tokens,
    users,
};
```

[[Back to Model list]](../README.md#documentation-for-models) [[Back to API list]](../README.md#documentation-for-api-endpoints) [[Back to README]](../README.md)
