param(
    [string]$Mode = "list",
    [string]$Address = ""
)

$ErrorActionPreference = "Stop"
[Console]::InputEncoding = [System.Text.UTF8Encoding]::new($false)
[Console]::OutputEncoding = [System.Text.UTF8Encoding]::new($false)

function Emit-Json($obj) {
    [Console]::Out.WriteLine(($obj | ConvertTo-Json -Compress -Depth 4))
    [Console]::Out.Flush()
}

function List-BleDevices {
    $selector = [Windows.Devices.Bluetooth.BluetoothLEDevice]::GetDeviceSelectorFromPairingState($true)
    $op = [Windows.Devices.Enumeration.DeviceInformation]::FindAllAsync($selector)
    $op.AsTask().Wait()
    $result = @()
    foreach ($di in $op.GetResults()) {
        try {
            $devOp = [Windows.Devices.Bluetooth.BluetoothLEDevice]::FromIdAsync($di.Id)
            $devOp.AsTask().Wait()
            $dev = $devOp.GetResults()
            if ($null -eq $dev) { continue }
            $hex = ("{0:X12}" -f $dev.BluetoothAddress)
            $mac = ($hex -replace '(..)(?!$)', '$1:')
            $result += @{
                address   = $mac
                name      = $di.Name
                connected = ($dev.ConnectionStatus -eq [Windows.Devices.Bluetooth.BluetoothConnectionStatus]::Connected)
                paired    = $true
            }
            $dev.Dispose()
        } catch {}
    }
    Emit-Json @{ type = "devices"; devices = $result }
}

function Connect-Atvv([string]$Mac) {
    $clean = ($Mac -replace '[:-]', '').Trim()
    $addr = [Convert]::ToUInt64($clean, 16)
    $devOp = [Windows.Devices.Bluetooth.BluetoothLEDevice]::FromBluetoothAddressAsync($addr)
    $devOp.AsTask().Wait()
    $dev = $devOp.GetResults()
    if ($null -eq $dev) {
        Emit-Json @{ type = "error"; msg = "BluetoothLEDevice not found" }
        exit 2
    }
    $connHandler = {
        param($sender, $args)
        if ($sender.ConnectionStatus -eq [Windows.Devices.Bluetooth.BluetoothConnectionStatus]::Disconnected) {
            Emit-Json @{ type = "disconnected"; msg = "BLE disconnected" }
        }
    }
    $dev.add_ConnectionStatusChanged($connHandler)

    $svcGuid = [Guid]"ab5e0001-5a21-4f05-bc7d-af01f617b664"
    $txGuid = [Guid]"ab5e0002-5a21-4f05-bc7d-af01f617b664"
    $audioGuid = [Guid]"ab5e0003-5a21-4f05-bc7d-af01f617b664"
    $ctlGuid = [Guid]"ab5e0004-5a21-4f05-bc7d-af01f617b664"

    $svcOp = $dev.GetGattServicesForUuidAsync($svcGuid, [Windows.Devices.Bluetooth.BluetoothCacheMode]::Uncached)
    $svcOp.AsTask().Wait()
    $services = $svcOp.GetResults().Services
    if ($services.Count -eq 0) {
        Emit-Json @{ type = "error"; msg = "ATVV GATT service ab5e0001 not found" }
        $dev.Dispose()
        exit 3
    }
    $svc = $services[0]

    function Get-Char($g) {
        $op = $svc.GetCharacteristicsForUuidAsync($g, [Windows.Devices.Bluetooth.BluetoothCacheMode]::Uncached)
        $op.AsTask().Wait()
        $chars = $op.GetResults().Characteristics
        if ($chars.Count -eq 0) { return $null }
        return $chars[0]
    }

    $txChar = Get-Char $txGuid
    $audioChar = Get-Char $audioGuid
    $ctlChar = Get-Char $ctlGuid
    if ($null -eq $txChar -or $null -eq $audioChar -or $null -eq $ctlChar) {
        Emit-Json @{ type = "error"; msg = "ATVV GATT characteristics missing" }
        $dev.Dispose()
        exit 4
    }

    $audioHandler = {
        param($sender, $args)
        $reader = [Windows.Storage.Streams.DataReader]::FromBuffer($args.CharacteristicValue)
        $len = $reader.UnconsumedBufferLength
        if ($len -gt 0) {
            $bytes = New-Object byte[] $len
            $reader.ReadBytes($bytes)
            Emit-Json @{ type = "audio"; data = ([BitConverter]::ToString($bytes) -replace '-', '') }
        }
    }
    $ctlHandler = {
        param($sender, $args)
        $reader = [Windows.Storage.Streams.DataReader]::FromBuffer($args.CharacteristicValue)
        $len = $reader.UnconsumedBufferLength
        if ($len -gt 0) {
            $bytes = New-Object byte[] $len
            $reader.ReadBytes($bytes)
            Emit-Json @{ type = "control"; data = ([BitConverter]::ToString($bytes) -replace '-', '') }
        }
    }

    $audioChar.add_ValueChanged($audioHandler)
    $ctlChar.add_ValueChanged($ctlHandler)
    $audioChar.WriteClientCharacteristicConfigurationDescriptorAsync([Windows.Devices.Bluetooth.GenericAttributeProfile.GattClientCharacteristicConfigurationDescriptorValue]::Notify).AsTask().Wait()
    $ctlChar.WriteClientCharacteristicConfigurationDescriptorAsync([Windows.Devices.Bluetooth.GenericAttributeProfile.GattClientCharacteristicConfigurationDescriptorValue]::Notify).AsTask().Wait()

    Emit-Json @{ type = "ready" }

    while ($true) {
        $line = [Console]::In.ReadLine()
        if ($null -eq $line -or $line -eq "quit") { break }
        if ($line.StartsWith("tx ")) {
            $hex = $line.Substring(3).Trim()
            if ($hex.Length -gt 0) {
                $bytes = for ($i = 0; $i -lt $hex.Length; $i += 2) { [Convert]::ToByte($hex.Substring($i, 2), 16) }
                $writer = [Windows.Storage.Streams.DataWriter]::new()
                $writer.WriteBytes($bytes)
                $buf = $writer.DetachBuffer()
                $txChar.WriteValueAsync($buf, [Windows.Devices.Bluetooth.GenericAttributeProfile.GattWriteOption]::WriteWithResponse).AsTask().Wait()
            }
        }
    }
    $dev.Dispose()
}

if ($Mode -eq "connect") {
    Connect-Atvv $Address
} else {
    List-BleDevices
}
