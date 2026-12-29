/** The characters of an address after the colon, each for five bits. */
const charset = 'qpzry9x8gf2tvdw0s3jn54khce6mua7l';

export interface AddressKind { version: number; type: string; signature: string; holds: string; starts: string[] }

/**
 * An address begins with a version byte that says what kind it is, and what follows are the bits of the key or hash. So the first
 * character is always the same for a kind, and the second has three bits of the version and two of the key or hash.
 */
const startsOf = (version: number, next = [0, 1, 2, 3]) => next.map((bits) => charset[version >> 3] + charset[((version & 7) << 2) | bits]);

/** Those of util/address.go. type is the script class that the backend names. */
export const addressKinds: AddressKind[] = [
  { version: 0, type: 'pubkey', signature: 'Schnorr', holds: 'Public key', starts: startsOf(0) },
  // Its keys all begin with the byte 2 or 3
  { version: 1, type: 'pubkeyecdsa', signature: 'ECDSA', holds: 'Public key', starts: startsOf(1, [0]) },
  { version: 2, type: 'pubkeyhash', signature: 'Schnorr', holds: 'Hash of a public key', starts: startsOf(2) },
  { version: 3, type: 'pubkeyhashecdsa', signature: 'ECDSA', holds: 'Hash of a public key', starts: startsOf(3) },
  { version: 4, type: 'pubkeyhashmldsa44', signature: 'ML-DSA-44', holds: 'Hash of a public key', starts: startsOf(4) },
  { version: 5, type: 'pubkeyhashmldsa65', signature: 'ML-DSA-65', holds: 'Hash of a public key', starts: startsOf(5) },
  { version: 6, type: 'pubkeyhashmldsa87', signature: 'ML-DSA-87', holds: 'Hash of a public key', starts: startsOf(6) },
  { version: 8, type: 'scripthash', signature: 'Any, the script decides', holds: 'Hash of a script, such as a multisig', starts: startsOf(8) },
  // It begins with how many signatures it needs: an instruction for up to 16, and a number after it for more
  { version: 9, type: 'multisig', signature: 'Schnorr or ECDSA', holds: 'Whole multisig script with its public keys', starts: startsOf(9, [1, 0]) },
];

/** What an address begins with tells its kind. */
export function kindOf(address: string): AddressKind | undefined {
  const start = address.slice(address.indexOf(':') + 1).slice(0, 2);
  return addressKinds.find(({ starts }) => starts.includes(start));
}
