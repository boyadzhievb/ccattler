# Spec Delta

## REMOVED Requirements

### Requirement: The memory store treats unchanged puts in transactions as etcd does
**Reason**: Moved to `fact-store-contract` as "A put in a transaction is written even when its value is unchanged",
which holds on every backend and is proven on both the memory store and a real etcd. The behaviour is unchanged.
**Migration**: The scenarios move with it: the transactional case to `TestStoreContract`, case
`TransactionUnchangedPutIsWritten`; the plain-put case to case `UnchangedPlainPutIsSkipped` of the requirement
"Reads and plain writes behave the same on every backend". `TestMemoryStoreTransactionUnchangedPutBumpsRevision`
is replaced by those cases.
